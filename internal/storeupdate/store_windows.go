// Package storeupdate checks, downloads and installs through Windows.Services.Store.
// Every WinRT call stays on the owning window's UI thread; waiting happens off it.
package storeupdate

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	combase             = windows.NewLazySystemDLL("combase.dll")
	roInitialize        = combase.NewProc("RoInitialize")
	roUninitialize      = combase.NewProc("RoUninitialize")
	roGetFactory        = combase.NewProc("RoGetActivationFactory")
	windowsCreateString = combase.NewProc("WindowsCreateString")
	windowsDeleteString = combase.NewProc("WindowsDeleteString")
	iidStoreStatics     = windows.GUID{Data1: 0x9c06ee5f, Data2: 0x15c0, Data3: 0x4e72, Data4: [8]byte{0x93, 0x30, 0xd6, 0x19, 0x1c, 0xeb, 0xd1, 0x9c}}
	iidInitializeWindow = windows.GUID{Data1: 0x3e68d4bd, Data2: 0x7135, Data3: 0x4d10, Data4: [8]byte{0x80, 0x18, 0x9f, 0xb6, 0xd9, 0xf3, 0x3f, 0xa1}}
	iidAsyncInfo        = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidUpdateIterable   = windows.GUID{Data1: 0x6b076c51, Data2: 0x849e, Data3: 0x5ec5, Data4: [8]byte{0xae, 0xd5, 0x9b, 0x05, 0x85, 0x59, 0x19, 0x02}}
)

// Slots and IIDs follow the Windows SDK windows.services.store.h / AsyncInfo.h ABI.
const (
	storeGetUpdates = 23
	storeDownload   = 24
	storeInstall    = 25
)

type object struct{ vtable *[27]uintptr }

//go:uintptrescapes
func (o *object) call(slot int, args ...uintptr) error {
	values := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	hr, _, _ := syscall.SyscallN(o.vtable[slot], values...)
	return resultError(hr)
}

func resultError(hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	switch uint32(hr) {
	case 0x80004004, 0x800704c7: // E_ABORT, ERROR_CANCELLED
		return context.Canceled
	case 0x80070070:
		return errors.New("updateStoreStorage")
	case 0x80072ee2, 0x80072ee7, 0x80072efd, 0x80072efe:
		return errors.New("updateStoreNetwork")
	}
	return fmt.Errorf("Microsoft Store HRESULT 0x%08x", uint32(hr))
}

func (o *object) query(iid *windows.GUID) (*object, error) {
	var result *object
	err := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&result)))
	return result, err
}

func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.vtable[2], uintptr(unsafe.Pointer(o)))
	}
}

type operation struct {
	value, info *object
	resultSlot  int
}

func newOperation(value *object, resultSlot int) (*operation, error) {
	info, err := value.query(&iidAsyncInfo)
	if err != nil {
		value.release()
		return nil, err
	}
	return &operation{value: value, info: info, resultSlot: resultSlot}, nil
}

func (o *operation) close(cancelPending bool) {
	if o == nil {
		return
	}
	var status uint32
	if o.info.call(7, uintptr(unsafe.Pointer(&status))) == nil {
		if status == 0 && cancelPending {
			_ = o.info.call(9) // IAsyncInfo.Cancel; do not Close a pending operation.
		} else if status != 0 {
			_ = o.info.call(10) // IAsyncInfo.Close
		}
	}
	o.info.release()
	o.value.release()
}

// Both status and GetResults belong to the UI thread that created the operation.
func (o *operation) ready() (bool, error) {
	var status uint32
	if err := o.info.call(7, uintptr(unsafe.Pointer(&status))); err != nil {
		return false, err
	}
	switch status {
	case 0: // Started
		return false, nil
	case 1: // Completed
		return true, nil
	case 2: // Canceled
		return true, context.Canceled
	default: // Error
		var hr uint32
		if err := o.info.call(8, uintptr(unsafe.Pointer(&hr))); err != nil {
			return true, err
		}
		if err := resultError(uintptr(hr)); err != nil {
			return true, err
		}
		return true, errors.New("updateFailed")
	}
}

func (o *operation) step() (bool, *object, error) {
	done, err := o.ready()
	if !done || err != nil {
		return done, nil, err
	}
	var result *object
	if err := o.value.call(o.resultSlot, uintptr(unsafe.Pointer(&result))); err != nil || result == nil {
		return true, nil, errors.New("updateStoreUnverified")
	}
	return true, result, nil
}

func hstring(value string) (uintptr, error) {
	name, err := windows.UTF16FromString(value)
	if err != nil {
		return 0, err
	}
	var handle uintptr
	hr, _, _ := windowsCreateString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&handle)))
	return handle, resultError(hr)
}

func activationFactory(name string, iid *windows.GUID) (*object, error) {
	class, err := hstring(name)
	if err != nil {
		return nil, err
	}
	defer windowsDeleteString.Call(class)
	var factory *object
	hr, _, _ := roGetFactory.Call(class, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	return factory, resultError(hr)
}

func openStore(window uintptr) (*object, error) {
	factory, err := activationFactory("Windows.Services.Store.StoreContext", &iidStoreStatics)
	if err != nil {
		return nil, err
	}
	defer factory.release()
	var store *object
	if err := factory.call(6, uintptr(unsafe.Pointer(&store))); err != nil { // GetDefault
		return nil, err
	}
	owner, err := store.query(&iidInitializeWindow)
	if err == nil {
		err = owner.call(3, window) // IInitializeWithWindow.Initialize
		owner.release()
	}
	if err != nil {
		store.release()
		return nil, err
	}
	return store, nil
}

// Run rechecks availability before transferring packages. prepare persists the
// package baseline off the UI thread, before Windows can terminate this process.
// dispatch must synchronously run its argument on the native window's UI thread.
func Run(lifetime context.Context, window uintptr, dispatch func(func()), action Action, prepare func([]PackageVersion) error, installPhase func(string)) (bool, error) {
	if action != Check && action != Download && action != Install {
		return false, errors.New("invalidRequest")
	}
	if window == 0 || dispatch == nil {
		return false, errors.New("updateStoreUnavailable")
	}
	var store, updates *object
	var pending *operation
	initialized := false
	installSubmitted := false
	ctx, cancel := context.WithTimeout(lifetime, 30*time.Minute)
	defer cancel()
	defer func() {
		dispatch(func() {
			pending.close(!installSubmitted)
			updates.release()
			store.release()
			if initialized {
				roUninitialize.Call()
			}
		})
	}()
	onMain := func(fn func() error) error {
		err := errors.New("updateStoreUnavailable")
		dispatch(func() { err = fn() })
		return err
	}
	if err := onMain(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		hr, _, _ := roInitialize.Call(0) // RO_INIT_SINGLETHREADED
		if err := resultError(hr); err != nil {
			return err
		}
		initialized = true
		var err error
		store, err = openStore(window)
		if err != nil {
			return err
		}
		var value *object
		if err = store.call(storeGetUpdates, uintptr(unsafe.Pointer(&value))); err != nil {
			return err
		}
		pending, err = newOperation(value, 8) // IAsyncOperation.GetResults
		return err
	}); err != nil {
		return false, err
	}
	// Poll IAsyncInfo rather than retaining Go callback pointers in WinRT.
	wait := func(waitCtx context.Context) (*object, error) {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			if err := waitCtx.Err(); err != nil {
				return nil, err
			}
			var done bool
			var result *object
			err := onMain(func() (err error) { done, result, err = pending.step(); return })
			// A failed status read says nothing about deployment. Keep the
			// lease and retry until a terminal status or host shutdown.
			if done || err != nil && !installSubmitted {
				return result, err
			}
			select {
			case <-waitCtx.Done():
				return nil, waitCtx.Err()
			case <-ticker.C:
			}
		}
	}
	var err error
	updates, err = wait(ctx)
	if err != nil {
		return false, err
	}
	var count uint32
	err = onMain(func() error { return updates.call(7, uintptr(unsafe.Pointer(&count))) }) // IVectorView.Size
	if err != nil || count == 0 || action == Check {
		return count > 0, err
	}
	var packages []PackageVersion
	if err = onMain(func() (err error) { packages, err = updatePackages(updates, count); return }); err != nil {
		return true, err
	}
	if prepare == nil {
		return true, errors.New("updateStorageFailed")
	}
	if err = prepare(packages); err != nil {
		return true, err
	}
	if err = onMain(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		items, err := updates.query(&iidUpdateIterable)
		if err != nil {
			return err
		}
		defer items.release()
		pending.close(true)
		pending = nil
		var value *object
		method := storeDownload
		if action == Install {
			method = storeInstall
		}
		if err = store.call(method, uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&value))); err != nil {
			return err
		}
		if action == Install {
			installSubmitted = true
			installPhase("installing")
		}
		pending, err = newOperation(value, 10) // IAsyncOperationWithProgress.GetResults
		return err
	}); err != nil {
		if installSubmitted {
			// Windows accepted the request but provided no usable observer.
			// Preserve the journal and lease until this host exits.
			installPhase("waitingStore")
			<-lifetime.Done()
			return true, errors.New("updateStoreUnverified")
		}
		return true, err
	}
	var result *object
	if action == Install {
		foreground, stop := context.WithTimeout(lifetime, 5*time.Minute)
		result, err = wait(foreground)
		stop()
		if errors.Is(err, context.DeadlineExceeded) && lifetime.Err() == nil {
			// Keep observing under the lease while the host is open. The user
			// can close it at either stage without cancelling deployment.
			installPhase("waitingStore")
			result, err = wait(lifetime)
		}
	} else {
		result, err = wait(ctx)
	}
	if err != nil {
		return true, err
	}
	var state uint32
	err = onMain(func() error {
		defer result.release()
		return result.call(6, uintptr(unsafe.Pointer(&state))) // OverallState
	})
	if err != nil {
		if action == Install {
			return true, errors.New("updateStoreUnverified")
		}
		return true, err
	}
	switch state {
	case 3: // Completed
		return true, nil
	case 4: // Canceled
		return true, context.Canceled
	case 6: // ErrorLowBattery
		return true, errors.New("updateStoreBattery")
	case 7, 8: // ErrorWiFiRecommended, ErrorWiFiRequired
		return true, errors.New("updateStoreWiFi")
	default:
		return true, errors.New("updateFailed")
	}
}
