package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unsafe"

	"commandmanager.local/core/internal/storeupdate"
	"commandmanager.local/core/internal/updater"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const startupRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const startupApprovalKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
const startupName = "YouRun"

func (h *Host) packagedStartup(ctx context.Context, enable *bool) (StartupSettings, error) {
	h.windowMu.RLock()
	dispatch := h.startupDispatch
	h.windowMu.RUnlock()
	value, err := storeupdate.StartupTask(ctx, dispatch, enable)
	if err != nil {
		return StartupSettings{}, err
	}
	state := StartupSettings{Supported: true}
	switch value {
	case storeupdate.StartupEnabled:
		state.Enabled = true
	case storeupdate.StartupDisabled:
	case storeupdate.StartupEnabledByPolicy:
		state.Enabled, state.Supported, state.Reason = true, false, "startupManaged"
	default:
		state.Supported, state.Reason = false, "startupDisabledBySystem"
	}
	if enable != nil && *enable != state.Enabled {
		return state, errors.New("startupDisabledBySystem")
	}
	return state, nil
}

func (h *Host) readStartup(ctx context.Context) (StartupSettings, error) {
	if updater.StoreManaged() {
		return h.packagedStartup(ctx, nil)
	}
	state := StartupSettings{Supported: true}
	key, err := registry.OpenKey(registry.CURRENT_USER, startupRunKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	defer key.Close()
	command, _, err := key.GetStringValue(startupName)
	if errors.Is(err, registry.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.Enabled = strings.TrimSpace(command) != ""
	if state.Enabled {
		executable, err := startupExecutable()
		if err != nil || !strings.EqualFold(strings.Trim(strings.TrimSpace(command), `"`), executable) {
			state.Reason = "startupOtherCopy"
		}
		blocked, err := startupBlocked()
		if err != nil {
			return state, err
		}
		if blocked {
			state.Enabled, state.Reason = false, "startupDisabledBySystem"
		}
	}
	return state, ctx.Err()
}

func startupBlocked() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, startupApprovalKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	value, _, err := key.GetBinaryValue(startupName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Windows uses 0, 2 or 6 for approved Run items. Unknown
	// records are treated as blocked; never rewrite the OS approval record.
	if len(value) < 4 {
		return true, nil
	}
	state := binary.LittleEndian.Uint32(value)
	return state != 0 && state != 2 && state != 6, nil
}

// Run invokes the normal GUI with no arguments. Use the logon time (not the
// reconnect or unlock time) to claim each desktop session once across hosts.
func loginSession(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	type wtsInfo struct { // WTSINFOW from wtsapi32.h
		State, SessionID                               uint32
		Counters                                       [6]uint32
		Station                                        [32]uint16
		Domain                                         [17]uint16
		User                                           [21]uint16
		Connect, Disconnect, LastInput, Logon, Current int64
	}
	dll := windows.NewLazySystemDLL("wtsapi32.dll")
	var info *wtsInfo
	var size uint32
	ok, _, err := dll.NewProc("WTSQuerySessionInformationW").Call(0, 0xffffffff, 24, // WTS_CURRENT_SESSION, WTSSessionInfo
		uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return "", err
	}
	defer dll.NewProc("WTSFreeMemory").Call(uintptr(unsafe.Pointer(info)))
	if info == nil || uintptr(size) < unsafe.Sizeof(*info) || info.Logon <= 0 {
		return "", errors.New("startupLoadFailed")
	}
	return fmt.Sprintf("windows-%d-%d", info.SessionID, info.Logon), nil
}

func (h *Host) writeStartup(ctx context.Context, enabled bool, executable string) error {
	if updater.StoreManaged() {
		_, err := h.packagedStartup(ctx, &enabled)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !enabled {
		key, err := registry.OpenKey(registry.CURRENT_USER, startupRunKey, registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer key.Close()
		err = key.DeleteValue(startupName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	blocked, err := startupBlocked()
	if err != nil {
		return err
	}
	if blocked {
		return errors.New("startupDisabledBySystem")
	}
	// Quote even paths without spaces; register only the GUI, without inherited
	// arguments, environment, command execution or a shell wrapper.
	command := `"` + executable + `"`
	if strings.ContainsAny(executable, "\"\r\n\x00") || len(utf16.Encode([]rune(command))) > 260 {
		return errors.New("invalid startup executable")
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, startupRunKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(startupName, command)
}
