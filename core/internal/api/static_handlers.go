package api

import (
	"context"
	"net/http"
)

func (s Server) staticData(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	patch := r.URL.Query().Get("patch")
	if kind == "guide" {
		var champions, items, runes, spells map[string]any
		load := func(kind string, dest *map[string]any) func(context.Context) error {
			return func(ctx context.Context) error {
				data, err := s.static.Get(ctx, kind, patch)
				*dest = data
				return err
			}
		}
		err := runConcurrentReads(r.Context(), load("champions", &champions), load("items", &items),
			load("runes", &runes), load("summoner-spells", &spells))
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"champions": champions, "items": items, "runes": runes, "spells": spells})
		return
	}
	data, err := s.static.Get(r.Context(), kind, patch)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, data)
}
