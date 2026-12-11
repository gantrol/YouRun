package storeupdate

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"commandmanager.local/core/internal/updater"
	"github.com/gofrs/flock"
)

type Action string

const (
	Check    Action = "check"
	Download Action = "download"
	Install  Action = "install"
)

type PackageVersion struct {
	Family  string `json:"family"`
	Version uint64 `json:"version"`
}

type Record struct {
	Schema    int              `json:"schema"`
	Status    string           `json:"status"`
	Packages  []PackageVersion `json:"packages"`
	UpdatedAt time.Time        `json:"updatedAt"`
}

func CaptureBaseline(packages []PackageVersion) ([]PackageVersion, error) {
	baseline := make([]PackageVersion, len(packages))
	for i, pkg := range packages {
		version, err := installedVersion(pkg.Family)
		if err != nil {
			return nil, errors.New("updateStoreUnverified")
		}
		baseline[i] = PackageVersion{Family: pkg.Family, Version: version}
	}
	return baseline, nil
}

func SaveRecord(status string, packages []PackageVersion) error {
	filename, err := recordPath()
	if err != nil {
		return err
	}
	if len(packages) == 0 || len(packages) > 128 {
		return errors.New("updateStorageFailed")
	}
	if err := updater.WriteJSON(filename, Record{1, status, packages, time.Now().UTC()}); err != nil {
		return errors.New("updateStorageFailed")
	}
	return nil
}

// Serialize the Store query and its resulting journal change across windows.
func BeginOperation() (func(), error) {
	filename, err := recordPath()
	if err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(filepath.Dir(filename), "operation.lock"))
	ok, err := lock.TryLock()
	if err != nil || !ok {
		lock.Close()
		if err != nil {
			return nil, errors.New("updateStorageFailed")
		}
		return nil, errors.New("updateBusy")
	}
	return func() { lock.Close() }, nil
}

// NoUpdates is called under the operation lock after a successful empty query.
// A missing offer invalidates a download, but cannot settle a pending deployment.
func NoUpdates() (string, error) {
	filename, err := recordPath()
	if err != nil {
		return "unverified", err
	}
	var record Record
	err = updater.ReadJSON(filename, &record)
	if os.IsNotExist(err) {
		return "current", nil
	}
	if err != nil || record.Schema != 1 {
		return "unverified", errors.New("updateStoreUnverified")
	}
	if record.Status != "downloaded" {
		return RestoredState()
	}
	if err := os.Remove(filename); err != nil && !os.IsNotExist(err) {
		return "unverified", errors.New("updateStorageFailed")
	}
	return "current", nil
}

// RestoredState uses installed package versions, never acceptance of a request,
// as evidence of completion. Uncertain installations retain their journal.
func RestoredState() (string, error) {
	filename, err := recordPath()
	if err != nil {
		return "", err
	}
	var record Record
	if err = updater.ReadJSON(filename, &record); os.IsNotExist(err) {
		return "idle", nil
	}
	if err != nil || record.Schema != 1 || len(record.Packages) == 0 || len(record.Packages) > 128 {
		return "unverified", errors.New("updateStoreUnverified")
	}
	allNewer := true
	for _, previous := range record.Packages {
		if previous.Family == "" {
			return "unverified", errors.New("updateStoreUnverified")
		}
		version, err := installedVersion(previous.Family)
		if err != nil {
			return "unverified", errors.New("updateStoreUnverified")
		}
		if version <= previous.Version {
			allNewer = false
		}
	}
	if allNewer {
		return "installed", nil
	}
	switch record.Status {
	case "downloaded":
		return "downloaded", nil
	case "pending":
		return "unverified", errors.New("updateStoreUnverified")
	default:
		return "unverified", errors.New("updateStoreUnverified")
	}
}
