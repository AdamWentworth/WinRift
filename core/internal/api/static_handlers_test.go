package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"winrift/core/internal/staticdata"
)

type guideCatalogFixture struct{}

func (guideCatalogFixture) DataDragonVersions(context.Context) ([]string, error) {
	return []string{"16.24.1", "16.12.2", "16.12.1"}, nil
}

func (guideCatalogFixture) DataDragonJSON(_ context.Context, version, path string) (any, error) {
	if version != "16.12.2" {
		return nil, fmt.Errorf("wrong version %s", version)
	}
	return path, nil
}

func TestGuideMetadataMatchesHistoricalPatch(t *testing.T) {
	server := Server{static: staticdata.NewService(guideCatalogFixture{})}
	req := httptest.NewRequest("GET", "/api/static/guide?patch=16.12", nil)
	req.SetPathValue("kind", "guide")
	rec := httptest.NewRecorder()
	server.staticData(rec, req)
	var data map[string]map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	for kind, path := range map[string]string{"champions": "champion.json", "items": "item.json", "spells": "summoner.json", "runes": "runesReforged.json"} {
		if data[kind]["version"] != "16.12.2" || data[kind]["data"] != path {
			t.Fatalf("wrong metadata for %s: %v", kind, data)
		}
	}
}
