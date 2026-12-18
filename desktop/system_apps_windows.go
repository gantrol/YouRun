package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AppsFolder is Windows' unified list of desktop shortcuts and packaged apps.
// Use its item IDs for icons and activation, including shortcuts with arguments.
var (
	getAppsFolder     = modShell32.NewProc("SHGetKnownFolderItem")
	getItemIDList     = modShell32.NewProc("SHGetIDListFromObject")
	itemIDListSize    = modShell32.NewProc("ILGetSize")
	executeShellItem  = modShell32.NewProc("ShellExecuteExW")
	iidShellItem      = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	bhidEnumItems     = windows.GUID{Data1: 0x94f60519, Data2: 0x2850, Data3: 0x4924, Data4: [8]byte{0xaa, 0x5a, 0xd1, 0x5e, 0x84, 0x86, 0x80, 0x39}}
	iidEnumShellItems = windows.GUID{Data1: 0x70629033, Data2: 0xe363, Data3: 0x4a28, Data4: [8]byte{0xa5, 0x67, 0x0d, 0xb7, 0x80, 0x06, 0xe6, 0xd7}}
)

func enterAppShell() (func(), error) {
	runtime.LockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if err != nil && !errors.Is(err, syscall.Errno(1)) { // S_FALSE is also success.
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() { windows.CoUninitialize(); runtime.UnlockOSThread() }, nil
}

type shellItem struct{ vtable *[8]uintptr }

func (s *shellItem) release() {
	syscall.SyscallN(s.vtable[2], uintptr(unsafe.Pointer(s)))
}

func (s *shellItem) name(kind uint32) string {
	var value *uint16
	hr, _, _ := syscall.SyscallN(s.vtable[5], uintptr(unsafe.Pointer(s)), uintptr(kind), uintptr(unsafe.Pointer(&value)))
	if int32(hr) < 0 || value == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(value))
	return windows.UTF16PtrToString(value)
}

func (s *shellItem) app() (installedApp, bool) {
	defer s.release()
	name, path := s.name(0), s.name(0x80028000) // SIGDN_NORMALDISPLAY, SIGDN_DESKTOPABSOLUTEPARSING
	if name == "" || path == "" || strings.Contains(strings.ToLower(path), "trash") {
		return installedApp{}, false
	}
	var list unsafe.Pointer
	hr, _, _ := getItemIDList.Call(uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&list)))
	if int32(hr) < 0 || list == nil {
		return installedApp{}, false
	}
	defer windows.CoTaskMemFree(list)
	size, _, _ := itemIDListSize.Call(uintptr(list))
	if size < 3 || size > 1<<20 {
		return installedApp{}, false
	}
	id := append([]byte(nil), unsafe.Slice((*byte)(list), int(size))...)
	return installedApp{Name: name, Source: filepath.Base(path), path: path, pidl: id}, true
}

func discoverInstalledApps(ctx context.Context) ([]installedApp, error) {
	leave, err := enterAppShell()
	if err != nil {
		return nil, err
	}
	defer leave()
	var folder, iterator *shellItem
	hr, _, _ := getAppsFolder.Call(uintptr(unsafe.Pointer(windows.FOLDERID_AppsFolder)), 0, 0,
		uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&folder)))
	if int32(hr) < 0 || folder == nil {
		return nil, errors.New("AppsFolder unavailable")
	}
	defer folder.release()
	// IShellItem::BindToHandler(BHID_EnumItems, IID_IEnumShellItems)
	hr, _, _ = syscall.SyscallN(folder.vtable[3], uintptr(unsafe.Pointer(folder)), 0,
		uintptr(unsafe.Pointer(&bhidEnumItems)), uintptr(unsafe.Pointer(&iidEnumShellItems)), uintptr(unsafe.Pointer(&iterator)))
	if int32(hr) < 0 || iterator == nil {
		return nil, errors.New("AppsFolder enumeration unavailable")
	}
	defer iterator.release()
	var apps []installedApp
	for ctx.Err() == nil {
		var item *shellItem
		var fetched uint32
		hr, _, _ = syscall.SyscallN(iterator.vtable[3], uintptr(unsafe.Pointer(iterator)), 1,
			uintptr(unsafe.Pointer(&item)), uintptr(unsafe.Pointer(&fetched)))
		if int32(hr) < 0 {
			return nil, errors.New("AppsFolder enumeration failed")
		}
		if fetched == 0 || item == nil {
			break
		}
		if app, ok := item.app(); ok {
			apps = append(apps, app)
		}
	}
	return apps, ctx.Err()
}

func installedAppIcon(app installedApp) string {
	leave, err := enterAppShell()
	if err != nil {
		return ""
	}
	defer leave()
	return shellIconDataURL(unsafe.Pointer(&app.pidl[0]), 0x8) // SHGFI_PIDL
}

func launchInstalledApp(ctx context.Context, app installedApp) error {
	leave, err := enterAppShell()
	if err != nil {
		return err
	}
	defer leave()
	if err := ctx.Err(); err != nil {
		return err
	}
	// SHELLEXECUTEINFOW, using the default action on the enumerated item.
	type executeInfo struct {
		Size, Mask                                uint32
		Window, Verb, File, Parameters, Directory uintptr
		Show                                      int32
		Instance                                  uintptr
		IDList                                    *byte
		Class, Key                                uintptr
		HotKey                                    uint32
		Icon, Process                             uintptr
	}
	const invokeIDList, noAsync, noUI = 0xc, 0x100, 0x400
	info := executeInfo{Mask: invokeIDList | noAsync | noUI, Show: windows.SW_SHOWNORMAL, IDList: &app.pidl[0]}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, err := executeShellItem.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return err
	}
	return nil
}
