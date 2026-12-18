package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"commandmanager.local/core/internal/storeupdate"
)

// dispatch runs synchronously on the native window's UI thread.
func (h *Host) SetStoreUpdateControls(window uintptr, dispatch func(func())) {
	h.windowMu.Lock()
	h.startupDispatch = dispatch
	h.windowMu.Unlock()
	h.updates.mu.Lock()
	h.updates.storeUpdate = func(ctx context.Context, action storeupdate.Action, prepare func([]storeupdate.PackageVersion) error, installPhase func(string)) (bool, error) {
		return storeupdate.Run(ctx, window, dispatch, action, prepare, installPhase)
	}
	h.updates.mu.Unlock()
}

func (h *Host) CanCloseForStoreInstall() bool {
	h.updates.mu.Lock()
	defer h.updates.mu.Unlock()
	state := h.updates.state
	return state.StoreManaged && (state.Phase == "preparingInstall" || state.Phase == "installing" || state.Phase == "waitingStore")
}

func (m *updateManager) beginStoreUpdate(action storeupdate.Action) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return errors.New("updateBusy")
	}
	if m.storeUpdate == nil {
		return errors.New("updateStoreUnavailable")
	}
	if action == storeupdate.Download && m.state.Phase != "available" || action == storeupdate.Install && m.state.Phase != "downloaded" {
		return errors.New("updateBusy")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.state.Phase, m.state.Error = "checking", ""
	switch action {
	case storeupdate.Download:
		m.state.Phase = "downloading"
	case storeupdate.Install:
		m.state.Phase = "preparingInstall"
	case "verify":
		m.state.Phase = "verifying"
	}
	go func() {
		defer cancel()
		phase, err := m.performStoreUpdate(ctx, action)
		if phase == "" {
			phase = "unverified"
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.cancel = nil
		m.state.Phase, m.state.Error = phase, updateError(err)
		if phase == "cancelled" {
			m.state.Error = ""
		}
	}()
	return nil
}

func (m *updateManager) performStoreUpdate(ctx context.Context, action storeupdate.Action) (phase string, err error) {
	if action == "verify" {
		return storeupdate.RestoredState()
	}
	end, err := storeupdate.BeginOperation()
	if err != nil {
		if action == storeupdate.Install {
			return "downloaded", err
		}
		return "failed", err
	}
	defer end()
	var releaseInstall func() error
	defer func() {
		if releaseInstall != nil && releaseInstall() != nil {
			phase, err = "unverified", errors.New("updateStoreOccupancyUnknown")
		}
	}()
	m.mu.Lock()
	run := m.storeUpdate
	m.mu.Unlock()
	var packages []storeupdate.PackageVersion
	requested := false
	available, err := run(ctx, action, func(values []storeupdate.PackageVersion) error {
		if action == storeupdate.Install {
			var err error
			releaseInstall, err = storeupdate.BeginInstall(ctx)
			if err != nil {
				return err
			}
		}
		baseline, err := storeupdate.CaptureBaseline(values)
		if err != nil {
			return err
		}
		packages = baseline
		if action != storeupdate.Install {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.host.client.CheckStoreInstallActivity(ctx); err != nil {
			return err
		}
		if err := storeupdate.CheckInstallProcesses(ctx, packages); err != nil {
			return err
		}
		if err := storeupdate.SaveRecord("pending", packages); err != nil {
			return err
		}
		requested = true
		return nil
	}, func(phase string) {
		m.mu.Lock()
		m.state.Phase = phase
		m.mu.Unlock()
	})
	if action == storeupdate.Install {
		if err != nil {
			// A timeout or host shutdown cannot prove that deployment was cancelled.
			if requested && (ctx.Err() != nil || err.Error() == "updateStoreUnverified") {
				return "unverified", err
			}
			if requested {
				if saveErr := storeupdate.SaveRecord("downloaded", packages); saveErr != nil {
					return "unverified", saveErr
				}
			}
			return "downloaded", err
		}
		if !available {
			return storeupdate.NoUpdates()
		}
		m.mu.Lock()
		m.state.Phase = "verifying"
		m.mu.Unlock()
		return storeupdate.RestoredState()
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "cancelled", nil
		}
		return "failed", err
	}
	if !available {
		return storeupdate.NoUpdates()
	}
	if action == storeupdate.Download {
		if err := storeupdate.SaveRecord("downloaded", packages); err != nil {
			return "failed", err
		}
		return "downloaded", nil
	}
	// A check after reopening must retain a previously completed download.
	if restored, _ := storeupdate.RestoredState(); restored == "downloaded" {
		return restored, nil
	}
	return "available", nil
}

func (h *Host) serveStoreUpdates(w http.ResponseWriter, r *http.Request, fail func(error)) {
	m := h.updates
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/api/updates":
			json.NewEncoder(w).Encode(m.snapshot())
		case "/api/updates/session":
			json.NewEncoder(w).Encode(map[string]any{"resume": nil, "candidate": false})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var err error
	switch r.URL.Path {
	case "/api/updates/check":
		err = m.beginStoreUpdate(storeupdate.Check)
	case "/api/updates/download":
		err = m.beginStoreUpdate(storeupdate.Download)
	case "/api/updates/install":
		err = m.beginStoreUpdate(storeupdate.Install)
	case "/api/updates/verify":
		err = m.beginStoreUpdate("verify")
	case "/api/updates/cancel":
		m.mu.Lock()
		if m.state.Phase == "preparingInstall" || m.state.Phase == "installing" || m.state.Phase == "waitingStore" || m.state.Phase == "verifying" {
			err = errors.New("updateBusy")
		} else if m.cancel != nil {
			m.cancel()
		}
		m.mu.Unlock()
	case "/api/updates/ready":
		// Readiness never starts a transfer or displays a Store consent dialog.
	default:
		err = errors.New("updateStoreManaged")
	}
	if err != nil {
		fail(err)
		return
	}
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
