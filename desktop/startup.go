package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"commandmanager.local/core/internal/database"
	"commandmanager.local/core/internal/updater"
)

type StartupSettings struct {
	Enabled   bool                      `json:"enabled"`
	Supported bool                      `json:"supported"`
	Reason    string                    `json:"reason,omitempty"`
	Services  *database.StartupServices `json:"services,omitempty"`
}

var startupMu sync.Mutex

// The OS registration is the source of truth. Opening a host never installs or
// repairs a login item, so an external disable remains effective.
func (h *Host) serveStartup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		fail(http.StatusMethodNotAllowed, "invalidRequest")
		return
	}
	startupMu.Lock()
	defer startupMu.Unlock()
	ctx := r.Context()
	store, err := database.Open(h.dataDir)
	if err != nil {
		fail(http.StatusInternalServerError, "storageFailed")
		return
	}
	plan, err := store.ReadStartupServices(ctx)
	if err != nil {
		fail(http.StatusInternalServerError, "startupLoadFailed")
		return
	}
	if r.Method == http.MethodPut {
		if h.updates.blocked() {
			fail(http.StatusConflict, "updateBusy")
			return
		}
		var input struct {
			Enabled    *bool    `json:"enabled"`
			CommandIDs []string `json:"commandIds"`
			Revision   *int64   `json:"revision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			fail(http.StatusBadRequest, "invalidRequest")
			return
		}
		switch {
		case input.Enabled != nil && input.CommandIDs == nil && input.Revision == nil:
			err = h.changeStartup(ctx, store, plan, *input.Enabled)
		case input.Enabled == nil && input.CommandIDs != nil && input.Revision != nil:
			if *input.Revision != plan.Revision {
				fail(http.StatusConflict, "conflict")
				return
			}
			err = h.selectStartupServices(ctx, store, plan, input.CommandIDs)
		default:
			fail(http.StatusBadRequest, "invalidRequest")
			return
		}
		if err != nil {
			switch err.Error() {
			case "startupUnsupported", "startupDisabledBySystem", "startupDevelopment", "conflict", "startupServiceUnavailable", "tooManyRuns":
				fail(http.StatusConflict, err.Error())
			default:
				fail(http.StatusInternalServerError, "startupSaveFailed")
			}
			return
		}
		plan, err = store.ReadStartupServices(ctx)
		if err != nil {
			fail(http.StatusInternalServerError, "startupLoadFailed")
			return
		}
	}
	settings, err := h.readStartup(ctx)
	if err != nil {
		fail(http.StatusInternalServerError, "startupLoadFailed")
		return
	}
	plan.Session = ""
	settings.Services = &plan
	json.NewEncoder(w).Encode(settings)
}

func (h *Host) changeStartup(ctx context.Context, store *database.Store, plan database.StartupServices, enabled bool) error {
	if !enabled {
		if err := h.writeStartup(ctx, false, ""); err != nil {
			return err
		}
		// Invalidate a login batch that is still submitting services.
		if len(plan.CommandIDs) > 0 {
			return store.SaveStartupServices(ctx, plan)
		}
		return nil
	}
	var executable string
	var err error
	if !updater.StoreManaged() {
		executable, err = startupExecutable()
		if err != nil {
			return err
		}
	}
	// Turning the switch on takes effect at the next login, even if a second
	// window is opened before then.
	if len(plan.CommandIDs) > 0 {
		plan.Session, err = loginSession(ctx)
		if err != nil {
			return err
		}
		if err := store.SaveStartupServices(ctx, plan); err != nil {
			return err
		}
	}
	return h.writeStartup(ctx, true, executable)
}

func startupExecutable() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", errors.New("startupSaveFailed")
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil || !filepath.IsAbs(executable) {
		return "", errors.New("startupSaveFailed")
	}
	// go run/go test executables and debugger binaries disappear after use.
	for _, part := range strings.FieldsFunc(executable, func(r rune) bool { return r == '/' || r == '\\' }) {
		if strings.HasPrefix(part, "go-build") || strings.HasPrefix(part, "__debug_bin") {
			return "", errors.New("startupDevelopment")
		}
	}
	if strings.HasSuffix(executable, ".test") || strings.HasSuffix(executable, ".test.exe") {
		return "", errors.New("startupDevelopment")
	}
	return executable, nil
}
