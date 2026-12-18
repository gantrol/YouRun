package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"

	"commandmanager.local/core/internal/database"
)

// Native launch targets never cross the renderer boundary. Pins store only
// identifiers and survive relaunches without importing software as commands.
type installedApp struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
	path   string
	pidl   []byte
}

type appCatalog struct {
	scan  sync.Mutex
	mu    sync.RWMutex
	items map[string]installedApp
}

func (c *appCatalog) lookup(id string) (installedApp, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	app, ok := c.items[id]
	return app, ok
}

func (c *appCatalog) refresh(ctx context.Context) ([]installedApp, error) {
	c.scan.Lock()
	defer c.scan.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	found, err := discoverInstalledApps(ctx)
	if err != nil {
		return nil, err
	}
	apps := make([]installedApp, 0, len(found))
	byID := make(map[string]installedApp, len(found))
	count := map[string]int{}
	for _, app := range found {
		app.Name = strings.TrimSpace(app.Name)
		name := strings.ToLower(app.Name)
		if name == "" || app.path == "" || strings.Contains(strings.ToLower(app.path), "trash") ||
			strings.HasPrefix(name, "uninstall ") || strings.HasPrefix(name, "卸载") {
			continue
		}
		identity := app.path
		if runtime.GOOS == "windows" {
			identity = strings.ToLower(identity)
		}
		sum := sha256.Sum256([]byte(identity))
		app.ID = hex.EncodeToString(sum[:16])
		if _, exists := byID[app.ID]; exists {
			continue
		}
		count[name]++
		byID[app.ID] = app
		apps = append(apps, app)
	}
	for i := range apps {
		if count[strings.ToLower(apps[i].Name)] == 1 {
			apps[i].Source = ""
		}
	}
	c.mu.Lock()
	c.items = byID
	c.mu.Unlock()
	return apps, nil
}

func (h *Host) serveSystemApps(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		if id := r.URL.Query().Get("icon"); id != "" {
			app, ok := h.apps.lookup(id)
			if !ok {
				fail(http.StatusNotFound, "systemAppUnavailable")
				return
			}
			json.NewEncoder(w).Encode(installedAppIcon(app))
			return
		}
	}
	if r.Method != http.MethodGet && h.updates.blocked() {
		fail(http.StatusConflict, "updateBusy")
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			ID string `json:"id"`
		}
		if !decodeAppInput(w, r, &input) || input.ID == "" {
			fail(http.StatusBadRequest, "invalidRequest")
			return
		}
		app, ok := h.apps.lookup(input.ID)
		if !ok {
			fail(http.StatusNotFound, "systemAppUnavailable")
			return
		}
		if err := launchInstalledApp(ctx, app); err != nil {
			fail(http.StatusInternalServerError, "systemAppOpenFailed")
			return
		}
		json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		return
	}
	store, err := database.Open(h.dataDir)
	if err != nil {
		fail(http.StatusInternalServerError, "storageFailed")
		return
	}
	key := "pinnedApps-" + runtime.GOOS
	switch r.Method {
	case http.MethodGet:
		apps, err := h.apps.refresh(ctx)
		if err != nil {
			fail(http.StatusServiceUnavailable, "systemAppsLoadFailed")
			return
		}
		pins := []string{}
		if err := store.ReadSetting(ctx, key, &pins); err != nil && !errors.Is(err, sql.ErrNoRows) {
			fail(http.StatusInternalServerError, "storageFailed")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"items": apps, "pins": pins})
	case http.MethodPut:
		var input struct {
			Pins     []string `json:"pins"`
			Previous []string `json:"previous"`
		}
		if !decodeAppInput(w, r, &input) || input.Pins == nil || input.Previous == nil || len(input.Pins) > 3 {
			fail(http.StatusBadRequest, "invalidRequest")
			return
		}
		seen := map[string]bool{}
		for _, id := range input.Pins {
			if _, ok := h.apps.lookup(id); !ok || seen[id] {
				fail(http.StatusBadRequest, "systemAppUnavailable")
				return
			}
			seen[id] = true
		}
		if err := store.SaveAppPins(ctx, key, input.Previous, input.Pins); errors.Is(err, database.ErrConflict) {
			fail(http.StatusConflict, "conflict")
			return
		} else if err != nil {
			fail(http.StatusInternalServerError, "storageFailed")
			return
		}
		json.NewEncoder(w).Encode(input.Pins)
	default:
		fail(http.StatusMethodNotAllowed, "invalidRequest")
	}
}

func decodeAppInput(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(&struct{}{}) == io.EOF
}
