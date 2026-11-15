package desktop

import (
	"encoding/json"
	"io"
	"net/http"

	"commandmanager.local/core/internal/database"
)

func (h *Host) serveFailureNotices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "invalidRequest")
		return
	}
	store, err := database.Open(h.dataDir)
	if err != nil {
		fail(http.StatusInternalServerError, "storageFailed")
		return
	}
	if r.Method == http.MethodGet {
		ids, err := store.DismissedRunFailures(r.Context())
		if err != nil {
			fail(http.StatusInternalServerError, "failureNoticeLoadFailed")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"runIds": ids})
		return
	}
	if h.updates.blocked() {
		fail(http.StatusConflict, "updateBusy")
		return
	}
	var request struct {
		RunIDs []string `json:"runIds"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || len(request.RunIDs) == 0 || len(request.RunIDs) > 1000 {
		fail(http.StatusBadRequest, "invalidRequest")
		return
	}
	for _, id := range request.RunIDs {
		if !eventRunID.MatchString(id) {
			fail(http.StatusBadRequest, "invalidRequest")
			return
		}
	}
	if err := store.DismissRunFailures(r.Context(), request.RunIDs); err != nil {
		fail(http.StatusInternalServerError, "failureNoticeSaveFailed")
		return
	}
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
