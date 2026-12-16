package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"winrift/core/internal/clickhouse"
	"winrift/core/internal/config"
	"winrift/core/internal/riot"
	"winrift/core/internal/staticdata"
)

func main() {
	action := flag.String("action", "", "one of: latest-patch, check-catalog, collecting, compile, archive, rollover, win-conditions, win-conditions-combined, item-slots, champion-guides, summoner-profiles, delete-raw")
	patch := flag.String("patch", "", "patch bucket, for example 16.10. For rollover, this is the target patch and defaults to the latest Data Dragon patch.")
	platform := flag.String("platform", "NA1", "platform route, or ALL for archive/delete-raw")
	queueID := flag.Int("queue", 420, "queue id")
	retainDays := flag.Int("retain-days", 30, "raw retention window after compile")
	backfill := flag.Bool("backfill", false, "backfill retained raw payload data before refreshing derived analytics")
	pruneRaw := flag.Bool("prune-raw", true, "delete archived raw payload/timeline rows after archive compilation")
	flag.Parse()

	if *action == "" || patchRequired(*action) && strings.TrimSpace(*patch) == "" {
		fmt.Fprintln(os.Stderr, "usage: patchctl -action latest-patch|check-catalog|collecting|compile|archive|rollover|win-conditions|win-conditions-combined|item-slots|champion-guides|summoner-profiles|delete-raw [-patch 16.10] [-platform NA1|ALL] [-queue 420] [-retain-days 30] [-backfill] [-prune-raw=true]")
		os.Exit(2)
	}

	cfg := config.Load()
	riotClient := riot.NewClient(cfg)
	staticService := staticdata.NewService(riotClient)

	ctx := context.Background()
	if *action == "latest-patch" {
		latestPatch, err := latestDataDragonPatchBucket(ctx, staticService)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(latestPatch)
		return
	}

	if *action == "check-catalog" {
		if err := checkCatalog(ctx, staticService, cfg.CollectorCurrentPatch, *patch); err != nil {
			log.Fatal(err)
		}
		return
	}

	repo, err := clickhouse.NewRepository(cfg)
	if err != nil {
		log.Fatalf("clickhouse: %v", err)
	}

	normalizedPlatform := riot.NormalizePlatform(*platform)
	switch *action {
	case "collecting":
		err = repo.MarkPatchCollecting(ctx, *patch, normalizedPlatform, uint16(*queueID))
	case "compile":
		retainedUntil := time.Now().Add(time.Duration(*retainDays) * 24 * time.Hour)
		err = repo.CompilePatchMetrics(ctx, *patch, normalizedPlatform, uint16(*queueID), retainedUntil)
	case "archive":
		retainedUntil := time.Now().Add(time.Duration(*retainDays) * 24 * time.Hour)
		err = archivePatch(ctx, repo, staticService, *patch, normalizedPlatform, uint16(*queueID), retainedUntil, *pruneRaw)
	case "rollover":
		retainedUntil := time.Now().Add(time.Duration(*retainDays) * 24 * time.Hour)
		err = rolloverPatchWindow(ctx, repo, staticService, *patch, cfg.CollectorCurrentPatch, cfg.CollectorPatchRetention, normalizedPlatform, uint16(*queueID), retainedUntil, *pruneRaw)
	case "win-conditions":
		err = repo.RefreshWinConditionMetrics(ctx, *patch, normalizedPlatform, uint16(*queueID))
	case "win-conditions-combined":
		err = repo.RefreshCombinedWinConditionMetrics(ctx, *patch, uint16(*queueID))
	case "item-slots":
		contexts, contextErr := itemSlotRefreshContexts(ctx, staticService, *patch)
		if contextErr != nil {
			err = contextErr
			break
		}
		if err = repo.RefreshItemSlotAnalytics(ctx, *patch, uint16(*queueID), contexts); err != nil {
			break
		}
		loadoutContexts, contextErr := startingLoadoutRefreshContexts(ctx, staticService, *patch)
		if contextErr != nil {
			err = contextErr
			break
		}
		err = repo.RefreshStartingLoadoutAnalytics(ctx, *patch, uint16(*queueID), loadoutContexts)
	case "champion-guides":
		if *backfill {
			if _, err = repo.BackfillParticipantPerformance(ctx, *patch, uint16(*queueID)); err != nil {
				break
			}
			if _, err = repo.BackfillChampionGuideEvents(ctx, *patch, uint16(*queueID)); err != nil {
				break
			}
		}
		err = repo.RefreshChampionGuideDerivedAnalytics(ctx, *patch, uint16(*queueID))
	case "summoner-profiles":
		if err = waitForMaintenancePressure(ctx, "summoner-profile-analytics"); err != nil {
			break
		}
		var profiles clickhouse.SummonerProfileRefreshResult
		profiles, err = repo.RefreshSummonerProfileAnalytics(ctx, uint16(*queueID))
		if err == nil {
			log.Printf("summoner profile summaries queue=%d identities=%d profiles=%d champions=%d champion_roles=%d recent_matches=%d builds=%d", *queueID, profiles.IdentityRows, profiles.ProfileRows, profiles.ChampionRows, profiles.ChampionRoleRows, profiles.RecentMatchRows, profiles.BuildRows)
		}
	case "delete-raw":
		err = deleteRawPatchData(ctx, repo, *patch, normalizedPlatform, uint16(*queueID))
	default:
		err = fmt.Errorf("unknown action %q", *action)
	}
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("patchctl action=%s patch=%s platform=%s queue=%d complete", *action, *patch, normalizedPlatform, *queueID)
}

func patchRequired(action string) bool {
	switch strings.TrimSpace(action) {
	case "latest-patch", "check-catalog", "rollover", "summoner-profiles":
		return false
	default:
		return true
	}
}

func archivePatch(ctx context.Context, repo *clickhouse.Repository, staticService *staticdata.Service, patch, platform string, queueID uint16, retainedUntil time.Time, pruneRaw bool) error {
	platforms, err := patchPlatforms(ctx, repo, patch, platform, queueID)
	if err != nil {
		return err
	}
	log.Printf("patch archive start patch=%s platforms=%s queue=%d prune_raw=%t", patch, strings.Join(platforms, ","), queueID, pruneRaw)

	pruned, err := repo.ArchiveAlreadyPruned(ctx, patch, platforms, queueID)
	if err != nil {
		return err
	}
	if pruned {
		log.Printf("patch archive preserving closed summaries patch=%s queue=%d", patch, queueID)
	} else if err := compileArchive(ctx, repo, staticService, patch, platforms, queueID, retainedUntil); err != nil {
		return err
	}
	if !pruneRaw {
		return nil
	}
	if err := waitForMaintenancePressure(ctx, "raw-prune"); err != nil {
		return err
	}
	log.Printf("patch archive raw prune patch=%s platform=%s queue=%d", patch, platform, queueID)
	if err := deleteRawPatchData(ctx, repo, patch, platform, queueID); err != nil {
		return fmt.Errorf("raw prune %s: %w", platform, err)
	}
	return nil
}

func compileArchive(ctx context.Context, repo *clickhouse.Repository, staticService *staticdata.Service, patch string, platforms []string, queueID uint16, retainedUntil time.Time) error {
	if err := waitForMaintenancePressure(ctx, "participant-performance"); err != nil {
		return err
	}
	performance, err := repo.BackfillParticipantPerformance(ctx, patch, queueID)
	if err != nil {
		return fmt.Errorf("participant performance backfill: %w", err)
	}
	log.Printf("patch archive participant performance patch=%s rows=%d", patch, performance.Rows)

	if err := waitForMaintenancePressure(ctx, "champion-guide-events"); err != nil {
		return err
	}
	events, err := repo.BackfillChampionGuideEvents(ctx, patch, queueID)
	if err != nil {
		return fmt.Errorf("champion guide event backfill: %w", err)
	}
	log.Printf("patch archive champion guide events patch=%s matches=%d skill_events=%d bans=%d", patch, events.Matches, events.SkillEvents, events.Bans)

	if err := waitForMaintenancePressure(ctx, "item-slot-analytics"); err != nil {
		return err
	}
	itemContexts, err := itemSlotRefreshContexts(ctx, staticService, patch)
	if err != nil {
		return fmt.Errorf("item slot contexts: %w", err)
	}
	if err := repo.RefreshItemSlotAnalytics(ctx, patch, queueID, itemContexts); err != nil {
		return fmt.Errorf("item slot analytics: %w", err)
	}
	loadoutContexts, err := startingLoadoutRefreshContexts(ctx, staticService, patch)
	if err != nil {
		return fmt.Errorf("starting loadout contexts: %w", err)
	}
	if err := repo.RefreshStartingLoadoutAnalytics(ctx, patch, queueID, loadoutContexts); err != nil {
		return fmt.Errorf("starting loadout analytics: %w", err)
	}
	log.Printf("patch archive item summaries patch=%s item_contexts=%d loadout_contexts=%d", patch, len(itemContexts), len(loadoutContexts))

	if err := waitForMaintenancePressure(ctx, "champion-guide-analytics"); err != nil {
		return err
	}
	if err := repo.RefreshChampionGuideDerivedAnalytics(ctx, patch, queueID); err != nil {
		return fmt.Errorf("champion guide derived analytics: %w", err)
	}
	log.Printf("patch archive champion guide summaries patch=%s complete", patch)

	if err := waitForMaintenancePressure(ctx, "summoner-profile-analytics"); err != nil {
		return err
	}
	profiles, err := repo.RefreshSummonerProfileAnalytics(ctx, queueID)
	if err != nil {
		return fmt.Errorf("summoner profile analytics: %w", err)
	}
	log.Printf("patch archive summoner profile summaries queue=%d identities=%d profiles=%d champions=%d champion_roles=%d recent_matches=%d builds=%d", queueID, profiles.IdentityRows, profiles.ProfileRows, profiles.ChampionRows, profiles.ChampionRoleRows, profiles.RecentMatchRows, profiles.BuildRows)

	for _, platform := range platforms {
		if err := waitForMaintenancePressure(ctx, "patch-compile-"+platform); err != nil {
			return err
		}
		log.Printf("patch archive compile platform patch=%s platform=%s queue=%d", patch, platform, queueID)
		if err := repo.CompilePatchMetrics(ctx, patch, platform, queueID, retainedUntil); err != nil {
			return fmt.Errorf("compile %s: %w", platform, err)
		}
	}
	if err := waitForMaintenancePressure(ctx, "combined-win-condition-metrics"); err != nil {
		return err
	}
	if err := repo.RefreshCombinedWinConditionMetrics(ctx, patch, queueID); err != nil {
		return fmt.Errorf("combined win condition metrics: %w", err)
	}
	log.Printf("patch archive combined win condition summaries patch=%s complete", patch)
	return nil
}

func deleteRawPatchData(ctx context.Context, repo *clickhouse.Repository, patch, platform string, queueID uint16) error {
	if strings.EqualFold(strings.TrimSpace(platform), "ALL") {
		return repo.DeleteRawPatchDataForPatch(ctx, patch, queueID)
	}
	platforms, err := patchPlatforms(ctx, repo, patch, platform, queueID)
	if err != nil {
		return err
	}
	for _, platform := range platforms {
		if err := repo.DeleteRawPatchData(ctx, patch, platform, queueID); err != nil {
			return err
		}
	}
	return nil
}

func patchPlatforms(ctx context.Context, repo *clickhouse.Repository, patch, platform string, queueID uint16) ([]string, error) {
	if strings.EqualFold(strings.TrimSpace(platform), "ALL") {
		platforms, err := repo.PatchPlatforms(ctx, patch, queueID)
		if err != nil {
			return nil, err
		}
		if len(platforms) == 0 {
			return nil, fmt.Errorf("patch %s has no stored platforms for queue %d", patch, queueID)
		}
		return platforms, nil
	}
	return []string{platform}, nil
}

func itemSlotRefreshContexts(ctx context.Context, staticService *staticdata.Service, patch string) ([]clickhouse.ItemSlotAnalyticsContext, error) {
	defaultItems, err := staticService.BuildItemIDs(ctx, patch, false, false)
	if err != nil {
		return nil, err
	}
	defaultStartingItems, err := staticService.StartingItemIDs(ctx, patch, false, false)
	if err != nil {
		return nil, err
	}
	jungleItems, err := staticService.BuildItemIDs(ctx, patch, true, false)
	if err != nil {
		return nil, err
	}
	jungleStartingItems, err := staticService.StartingItemIDs(ctx, patch, true, false)
	if err != nil {
		return nil, err
	}
	supportItems, err := staticService.BuildItemIDs(ctx, patch, false, true)
	if err != nil {
		return nil, err
	}
	supportStartingItems, err := staticService.StartingItemIDs(ctx, patch, false, true)
	if err != nil {
		return nil, err
	}
	return []clickhouse.ItemSlotAnalyticsContext{
		{Key: "DEFAULT", ItemIDs: defaultItems, StartingItemIDs: defaultStartingItems},
		{Key: "JUNGLE", ItemIDs: jungleItems, StartingItemIDs: jungleStartingItems},
		{Key: "SUPPORT", ItemIDs: supportItems, StartingItemIDs: supportStartingItems},
	}, nil
}

func startingLoadoutRefreshContexts(ctx context.Context, staticService *staticdata.Service, patch string) ([]clickhouse.StartingLoadoutAnalyticsContext, error) {
	defaultCosts, err := staticService.OpeningItemCosts(ctx, patch, false, false)
	if err != nil {
		return nil, err
	}
	jungleCosts, err := staticService.OpeningItemCosts(ctx, patch, true, false)
	if err != nil {
		return nil, err
	}
	supportCosts, err := staticService.OpeningItemCosts(ctx, patch, false, true)
	if err != nil {
		return nil, err
	}
	return []clickhouse.StartingLoadoutAnalyticsContext{
		{Key: "DEFAULT", OpeningItemCosts: defaultCosts},
		{Key: "JUNGLE", OpeningItemCosts: jungleCosts},
		{Key: "SUPPORT", OpeningItemCosts: supportCosts},
	}, nil
}
