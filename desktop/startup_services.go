package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"commandmanager.local/core/internal/database"
	"commandmanager.local/core/internal/engine"
)

func (h *Host) startupCandidates(ctx context.Context) (map[string]bool, error) {
	defs, err := h.workspace.Definitions(ctx)
	if err != nil {
		return nil, err
	}
	candidates := make(map[string]bool, len(defs.Commands))
	for _, c := range defs.Commands {
		candidates[c.ID] = len(c.Fields) == 0 && filepath.IsAbs(c.Directory) &&
			!strings.Contains(strings.ToLower(c.Directory), "trash") &&
			(c.Platform != "macOS" || runtime.GOOS == "darwin") &&
			(c.Platform != "Windows" || runtime.GOOS == "windows")
	}
	return candidates, nil
}

func (h *Host) selectStartupServices(ctx context.Context, store *database.Store, plan database.StartupServices, ids []string) error {
	if len(ids) > 16 {
		return errors.New("tooManyRuns")
	}
	candidates, err := h.startupCandidates(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !candidates[id] {
			return errors.New("startupServiceUnavailable")
		}
		delete(candidates, id) // Reject duplicates.
	}
	if len(ids) > 0 {
		state, err := h.readStartup(ctx)
		if err != nil {
			return err
		}
		if !state.Enabled || state.Reason == "startupOtherCopy" {
			return errors.New("startupDisabledBySystem")
		}
		plan.Session, err = loginSession(ctx)
		if err != nil {
			return err
		}
	}
	plan.CommandIDs, plan.Failures = ids, nil
	return store.SaveStartupServices(ctx, plan)
}

// Called by the GUI host once its native window is ready. CLI invocations,
// independent executors, renderer reloads and update candidates never enter it.
func (h *Host) startLoginServices() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if h.updates.blocked() {
		return
	}
	store, err := database.Open(h.dataDir)
	if err != nil {
		return
	}
	plan, err := store.ReadStartupServices(ctx)
	if err != nil || len(plan.CommandIDs) == 0 || len(plan.CommandIDs) > 16 {
		return
	}
	state, err := h.readStartup(ctx)
	if err != nil || !state.Enabled || state.Reason == "startupOtherCopy" {
		return
	}
	session, err := loginSession(ctx)
	if err != nil || session == "" || session == plan.Session {
		return
	}
	candidates, err := h.startupCandidates(ctx)
	if err != nil {
		return
	}
	// An older host may have removed commands without pruning its settings.
	plan.CommandIDs = slices.DeleteFunc(plan.CommandIDs, func(id string) bool {
		_, exists := candidates[id]
		return !exists
	})
	plan.Session, plan.Failures = session, nil
	if err := store.SaveStartupServices(ctx, plan); err != nil {
		return
	}
	plan.Revision++
	plan.Failures = map[string]string{}
	for _, id := range plan.CommandIDs {
		if ctx.Err() != nil || h.updates.blocked() {
			break
		}
		current, err := store.ReadStartupServices(ctx)
		if err != nil || current.Revision != plan.Revision {
			return
		}
		if !candidates[id] {
			plan.Failures[id] = "startupServiceUnavailable"
			continue
		}
		// Use the normal workspace launch path, including directory resolution,
		// duplicate exclusion, logs, activity tracking and the Store install lock.
		body, _ := json.Marshal(engine.Launch{ID: engine.ID(), CommandID: id})
		status, data, err := h.workspace.Request(ctx, http.MethodPost, "/api/run", body)
		if err == nil && status == http.StatusOK {
			continue
		}
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &failure) != nil || failure.Error == "" {
			failure.Error = "startFailed"
		}
		if failure.Error != "alreadyRunning" {
			plan.Failures[id] = failure.Error
		}
	}
	if len(plan.Failures) > 0 {
		_ = store.SaveStartupServices(ctx, plan)
	}
}
