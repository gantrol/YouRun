//go:build !windows && !darwin

package desktop

import (
	"context"
	"errors"
)

func (h *Host) readStartup(context.Context) (StartupSettings, error) {
	return StartupSettings{Reason: "startupUnsupported"}, nil
}

func (h *Host) writeStartup(context.Context, bool, string) error {
	return errors.New("startupUnsupported")
}

func loginSession(context.Context) (string, error) { return "", nil }
