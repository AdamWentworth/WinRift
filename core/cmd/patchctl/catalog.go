package main

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"

	"winrift/core/internal/clickhouse"
	"winrift/core/internal/staticdata"
	"winrift/core/internal/winconditions"
)

// A failed check is actionable on its own, but must not stall patch maintenance.
func checkCatalog(ctx context.Context, service *staticdata.Service, previous, target string) error {
	catalog, err := winconditions.LoadCatalog()
	if err != nil {
		return err
	}
	if previous == "" {
		previous = catalog.Patch
	}
	champions, version, err := catalogEntries(ctx, service, "champions", target)
	if err != nil {
		return err
	}
	profiles := make(map[string]bool, len(catalog.Profiles))
	for _, profile := range catalog.Profiles {
		profiles[strconv.Itoa(int(profile.ChampionID))] = true
	}
	var warnings []string
	for key, raw := range champions {
		champion, _ := raw.(map[string]any)
		id, _ := champion["key"].(string)
		if !profiles[id] {
			warnings = append(warnings, fmt.Sprintf("missing strategy profile for %s (%s)", key, id))
		}
	}
	log.Printf("catalog version=%s champions=%d missing_profiles=%d", version, len(champions), len(warnings))
	slices.Sort(warnings)
	for _, warning := range warnings {
		log.Printf("catalog review: %s", warning)
	}

	now, err := buildItems(ctx, service, version)
	if err != nil {
		return err
	}
	before, err := buildItems(ctx, service, previous)
	if err != nil {
		return err
	}
	changes := itemReviews(before, now)
	log.Printf("catalog version=%s build_items=%d compared_with=%s review_items=%d", version, len(now), previous, len(changes))
	for _, warning := range changes {
		log.Printf("catalog review: %s", warning)
	}
	if len(warnings)+len(changes) > 0 {
		return fmt.Errorf("catalog %s needs review (missing profiles=%d, flagged items=%d)", version, len(warnings), len(changes))
	}
	return nil
}

func catalogEntries(ctx context.Context, service *staticdata.Service, kind, patch string) (map[string]any, string, error) {
	payload, err := service.Get(ctx, kind, patch)
	if err != nil {
		return nil, "", fmt.Errorf("check %s for patch %q: %w", kind, patch, err)
	}
	data, _ := payload["data"].(map[string]any)
	entries, _ := data["data"].(map[string]any)
	version, _ := payload["version"].(string)
	if len(entries) == 0 {
		return nil, "", fmt.Errorf("empty Data Dragon %s catalog for %s", kind, version)
	}
	return entries, version, nil
}

type catalogItem struct {
	name string
	tags map[string]bool
}

func buildItems(ctx context.Context, service *staticdata.Service, patch string) (map[int]catalogItem, error) {
	entries, version, err := catalogEntries(ctx, service, "items", patch)
	if err != nil {
		return nil, err
	}
	ids, err := service.BuildItemIDs(ctx, version, false, false)
	if err != nil {
		return nil, err
	}
	out := make(map[int]catalogItem, len(ids))
	for _, id := range ids {
		raw, _ := entries[strconv.FormatUint(uint64(id), 10)].(map[string]any)
		name, _ := raw["name"].(string)
		tags, _ := raw["tags"].([]any)
		item := catalogItem{name: name, tags: map[string]bool{}}
		for _, value := range tags {
			if tag, ok := value.(string); ok {
				item.tags[tag] = true
			}
		}
		if !item.tags["Boots"] {
			out[int(id)] = item
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no eligible build items for %s", version)
	}
	return out, nil
}

func itemReviews(before, now map[int]catalogItem) []string {
	var warnings []string
	for id, item := range now {
		old, known := before[id]
		tags := clickhouse.BuildVariantItemTags(id)
		reason := ""
		switch {
		case !known:
			reason = "new build item"
		case old.name != item.name || !maps.Equal(old.tags, item.tags):
			reason = "name or tags changed"
		case slices.Contains(tags, "ap") && !item.tags["SpellDamage"]:
			reason = "AP classification lacks spell damage"
		case slices.Contains(tags, "lethality") && !item.tags["ArmorPenetration"]:
			reason = "lethality classification lacks armor penetration"
		case slices.Contains(tags, "crit") && !item.tags["CriticalStrike"]:
			reason = "crit classification lacks critical strike"
		case slices.Contains(tags, "tank") && !(item.tags["Health"] || item.tags["Armor"] || item.tags["SpellBlock"]):
			reason = "tank classification lacks defensive stats"
		}
		if reason != "" {
			warnings = append(warnings, fmt.Sprintf("%s (%d) %s, build tags %v", item.name, id, reason, tags))
		}
	}
	for id, item := range before {
		if _, ok := now[id]; !ok {
			warnings = append(warnings, fmt.Sprintf("%s (%d) left the build item pool", item.name, id))
		}
	}
	slices.Sort(warnings)
	return warnings
}
