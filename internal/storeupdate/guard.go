package storeupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"commandmanager.local/core/internal/updater"
	"github.com/gofrs/flock"
)

var processGuard struct {
	mu     sync.Mutex
	launch sync.RWMutex
	lease  *flock.Flock
	root   string
}

// EnterProcess holds a shared, package-scoped lease for the process lifetime.
// Windows releases it even if deployment terminates the GUI or an executor.
func EnterProcess() error {
	if !updater.StoreManaged() {
		return nil
	}
	processGuard.mu.Lock()
	defer processGuard.mu.Unlock()
	if processGuard.lease != nil {
		return nil
	}
	root, err := packageDirectory()
	if err != nil {
		return errors.New("updateStoreUnavailable")
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return errors.New("updateStorageFailed")
	}
	lease := flock.New(filepath.Join(root, "processes.lock"))
	ok, err := lease.TryRLock()
	if err != nil || !ok {
		lease.Close()
		return errors.New("updateStoreInstalling")
	}
	processGuard.root, processGuard.lease = root, lease
	return nil
}

// AcquireLaunch also excludes launches inside the GUI that owns an install.
func AcquireLaunch() (func(), error) {
	if !updater.StoreManaged() {
		return func() {}, nil
	}
	if err := EnterProcess(); err != nil {
		return nil, err
	}
	if !processGuard.launch.TryRLock() {
		return nil, errors.New("updateStoreInstalling")
	}
	return processGuard.launch.RUnlock, nil
}

// BeginInstall upgrades this process's lease only when no other GUI, CLI or
// detached executor is alive. The serial lock prevents competing upgrades.
func BeginInstall(ctx context.Context) (func() error, error) {
	if err := EnterProcess(); err != nil {
		return nil, err
	}
	if !updater.StoreManaged() {
		return nil, errors.New("updateStoreUnavailable")
	}
	if !processGuard.launch.TryLock() {
		return nil, errors.New("updateStoreOccupied")
	}
	processGuard.mu.Lock()
	defer processGuard.mu.Unlock()
	serial := flock.New(filepath.Join(processGuard.root, "install.lock"))
	ok, err := serial.TryLock()
	if err != nil || !ok {
		serial.Close()
		processGuard.launch.Unlock()
		return nil, errors.New("updateStoreOccupied")
	}
	restore := func() error {
		// No other installer can upgrade while serial is held.
		err := processGuard.lease.Unlock()
		if err == nil {
			var restored bool
			restored, err = processGuard.lease.TryRLock()
			if err == nil && !restored {
				err = errors.New("updateStoreOccupancyUnknown")
			}
		}
		serial.Close()
		// Keep local launches blocked if restoring the lease failed.
		if err == nil {
			processGuard.launch.Unlock()
		}
		return err
	}
	if err = processGuard.lease.Unlock(); err == nil {
		ok, err = processGuard.lease.TryLock()
	}
	if err != nil || !ok {
		if restore() != nil {
			return nil, errors.New("updateStoreOccupancyUnknown")
		}
		return nil, errors.New("updateStoreOccupied")
	}
	// Older releases do not participate in the lease protocol.
	if err = checkPackageProcesses(ctx); err != nil {
		if restore() != nil {
			return nil, errors.New("updateStoreOccupancyUnknown")
		}
		return nil, err
	}
	return func() error {
		processGuard.mu.Lock()
		defer processGuard.mu.Unlock()
		return restore()
	}, nil
}

func recordPath() (string, error) {
	if err := EnterProcess(); err != nil {
		return "", err
	}
	processGuard.mu.Lock()
	defer processGuard.mu.Unlock()
	if processGuard.root == "" {
		return "", errors.New("updateStoreUnavailable")
	}
	return filepath.Join(processGuard.root, "installation.json"), nil
}

func CheckInstallProcesses(ctx context.Context, packages []PackageVersion) error {
	families := make([]string, 0, len(packages))
	for _, pkg := range packages {
		families = append(families, pkg.Family)
	}
	return checkPackageProcesses(ctx, families...)
}
