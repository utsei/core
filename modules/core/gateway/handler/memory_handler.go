package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/utsei/core/internal/pkg/memory"
)

func NewMemoryHandler(store *memory.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if store == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "local memory is disabled"})
			return
		}
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "application/json is required"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var req struct {
			Action string `json:"action"`
			Key    string `json:"key"`
			Value  string `json:"value"`
			Query  string `json:"query"`
		}
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid memory request"})
			return
		}
		switch req.Action {
		case "search":
			if strings.TrimSpace(req.Query) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "query is required"})
				return
			}
			writeJSON(w, http.StatusOK, store.Search(req.Query))
			return
		case "remember":
			err := store.Remember(req.Key, req.Value)
			switch {
			case errors.Is(err, memory.ErrInvalidFact):
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			case errors.Is(err, memory.ErrFull):
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			case err != nil:
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not write memory"})
			default:
				writeJSON(w, http.StatusOK, map[string]bool{"saved": true})
			}
		case "forget":
			if strings.TrimSpace(req.Key) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "key is required"})
				return
			}
			deleted, err := store.Forget(req.Key)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not write memory"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"deleted": deleted})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown memory action"})
		}
	})
}
