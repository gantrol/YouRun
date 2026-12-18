package storeupdate

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows.ApplicationModel.StartupTask, windows.applicationmodel.h.
var iidStartupTaskStatics = windows.GUID{Data1: 0xee5b60bd, Data2: 0xa148, Data3: 0x41a7, Data4: [8]byte{0xb2, 0x6e, 0xe8, 0xb8, 0x8a, 0x1e, 0x62, 0xf8}}

const (
	StartupDisabled = iota
	StartupDisabledByUser
	StartupEnabled
	StartupDisabledByPolicy
	StartupEnabledByPolicy
)

// StartupTask reads the packaged task, optionally changing it on explicit request.
// Wait off the window thread, including while the OS handles a consent prompt.
func StartupTask(ctx context.Context, dispatch func(func()), enable *bool) (int32, error) {
	if dispatch == nil {
		return 0, errors.New("startupUnsupported")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	onMain := func(fn func() error) error {
		err := errors.New("startupUnsupported")
		dispatch(func() { err = fn() })
		return err
	}
	var task *object
	var pending *operation
	var state int32
	initialized := false
	defer func() {
		dispatch(func() {
			pending.close(true)
			task.release()
			if initialized {
				roUninitialize.Call()
			}
		})
	}()
	err := onMain(func() error {
		hr, _, _ := roInitialize.Call(0)
		if err := resultError(hr); err != nil {
			return err
		}
		initialized = true
		factory, err := activationFactory("Windows.ApplicationModel.StartupTask", &iidStartupTaskStatics)
		if err != nil {
			return err
		}
		defer factory.release()
		id, err := hstring("YouRunStartup")
		if err != nil {
			return err
		}
		defer windowsDeleteString.Call(id)
		var value *object
		if err = factory.call(7, id, uintptr(unsafe.Pointer(&value))); err != nil { // GetAsync
			return err
		}
		pending, err = newOperation(value, 8)
		return err
	})
	if err != nil {
		return 0, err
	}
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		err = onMain(func() error {
			ready, err := pending.ready()
			if !ready || err != nil {
				return err
			}
			op := pending
			pending = nil
			defer op.close(false)
			if task != nil { // RequestEnableAsync returns an enum, not an interface.
				return op.value.call(op.resultSlot, uintptr(unsafe.Pointer(&state)))
			}
			if err := op.value.call(op.resultSlot, uintptr(unsafe.Pointer(&task))); err != nil || task == nil {
				return errors.New("startupLoadFailed")
			}
			if err := task.call(8, uintptr(unsafe.Pointer(&state))); err != nil || enable == nil {
				return err
			}
			switch {
			case *enable && state == StartupDisabled:
				var value *object
				if err = task.call(6, uintptr(unsafe.Pointer(&value))); err != nil {
					return err
				}
				pending, err = newOperation(value, 8)
				return err
			case !*enable && state == StartupEnabled:
				if err = task.call(7); err != nil { // Disable
					return err
				}
				return task.call(8, uintptr(unsafe.Pointer(&state)))
			}
			return nil
		})
		if err != nil || pending == nil {
			return state, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-ticker.C:
		}
	}
}
