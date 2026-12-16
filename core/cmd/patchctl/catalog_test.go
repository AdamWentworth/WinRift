package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"winrift/core/internal/staticdata"
)

type catalogFixture struct{ championID string }

func (catalogFixture) DataDragonVersions(context.Context) ([]string, error) {
	return []string{"16.24.1", "16.23.1"}, nil
}

func (f catalogFixture) DataDragonJSON(_ context.Context, version, path string) (any, error) {
	switch path {
	case "champion.json":
		return map[string]any{"data": map[string]any{"Test": map[string]any{"key": f.championID}}}, nil
	case "item.json":
		return map[string]any{"data": map[string]any{
			"6665": map[string]any{"name": "Jak'Sho", "tags": []any{"Health", "Armor"}, "gold": map[string]any{"total": 3000, "purchasable": true}},
		}}, nil
	}
	return nil, fmt.Errorf("unexpected file %s for %s", path, version)
}

func TestCatalogChecksRealRosterIDs(t *testing.T) {
	for _, test := range []struct {
		id      string
		missing bool
	}{{"805", false}, {"65535", true}} {
		service := staticdata.NewService(catalogFixture{championID: test.id})
		err := checkCatalog(context.Background(), service, "16.23", "")
		if test.missing {
			if err == nil || !strings.Contains(err.Error(), "missing profiles=1, flagged items=0") {
				t.Fatalf("missing champion not flagged: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogChecksItemChangesAndStaleTags(t *testing.T) {
	tank := catalogItem{"Jak'Sho", map[string]bool{"Health": true, "Armor": true}}
	ap := catalogItem{"Deathcap", map[string]bool{"Armor": true}}
	before := map[int]catalogItem{6665: tank, 3089: ap, 2: {"Retired", nil}, 3: {"Changed", map[string]bool{"Damage": true}}}
	now := map[int]catalogItem{6665: tank, 3089: ap, 1: {"New", nil}, 3: {"Changed", map[string]bool{"Health": true}}}
	got := itemReviews(before, now)
	if len(got) != 4 {
		t.Fatalf("expected exactly four reviews, got %v", got)
	}
	for _, want := range []string{"AP classification", "new build item", "left the build item pool", "name or tags changed"} {
		if !strings.Contains(strings.Join(got, "\n"), want) {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
}
