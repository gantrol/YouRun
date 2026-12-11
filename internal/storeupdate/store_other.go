//go:build !windows

package storeupdate

import (
	"context"
	"errors"
)

func Run(context.Context, uintptr, func(func()), Action, func([]PackageVersion) error, func(string)) (bool, error) {
	return false, errors.New("updateStoreUnavailable")
}

func packageDirectory() (string, error)       { return "", errors.New("updateStoreUnavailable") }
func installedVersion(string) (uint64, error) { return 0, errors.New("updateStoreUnavailable") }
func checkPackageProcesses(context.Context, ...string) error {
	return errors.New("updateStoreUnavailable")
}
