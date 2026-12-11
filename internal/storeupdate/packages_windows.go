package storeupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	packageKernel     = windows.NewLazySystemDLL("kernel32.dll")
	getCurrentFamily  = packageKernel.NewProc("GetCurrentPackageFamilyName")
	getProcessFamily  = packageKernel.NewProc("GetPackageFamilyName")
	getFamilyPackages = packageKernel.NewProc("GetPackagesByPackageFamily")
)

func currentFamily() (string, error) {
	var size uint32 = 256
	buffer := make([]uint16, size)
	code, _, _ := getCurrentFamily.Call(uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if code != 0 {
		return "", windows.Errno(code)
	}
	return windows.UTF16ToString(buffer), nil
}

// ExecutionAlias resolves through the package family across Store upgrades.
func ExecutionAlias() (string, error) {
	family, err := currentFamily()
	if err != nil {
		return "", err
	}
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Microsoft", "WindowsApps", family, "yourun.exe"), nil
}

func packageDirectory() (string, error) {
	family, err := currentFamily()
	if err != nil {
		return "", err
	}
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(strings.ToLower(family)))
	return filepath.Join(base, "YouRun", "store", hex.EncodeToString(digest[:])), nil
}

// Package full names have five underscore-separated fields; package names do
// not contain underscores. Version comparison uses all four uint16 components.
func fullNameVersion(name string) (uint64, error) {
	parts := strings.Split(name, "_")
	if len(parts) != 5 {
		return 0, errors.New("updateStoreUnverified")
	}
	version := strings.Split(parts[1], ".")
	if len(version) != 4 {
		return 0, errors.New("updateStoreUnverified")
	}
	var result uint64
	for _, part := range version {
		value, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return 0, errors.New("updateStoreUnverified")
		}
		result = result<<16 | value
	}
	return result, nil
}

func installedVersion(family string) (uint64, error) {
	name, err := windows.UTF16PtrFromString(family)
	if err != nil {
		return 0, err
	}
	var count, size uint32
	code, _, _ := getFamilyPackages.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&size)), 0)
	if code != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || count == 0 || count > 128 || size == 0 || size > 65536 {
		return 0, errors.New("updateStoreUnverified")
	}
	names, buffer := make([]*uint16, count), make([]uint16, size)
	code, _, _ = getFamilyPackages.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&names[0])), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if code != 0 {
		return 0, windows.Errno(code)
	}
	var newest uint64
	for _, name := range names[:count] {
		fullName := windows.UTF16PtrToString(name)
		parts := strings.Split(fullName, "_")
		if len(parts) == 5 && parts[3] != "" {
			continue
		} // Resource packages do not prove the main package was updated.
		version, err := fullNameVersion(fullName)
		if err != nil {
			return 0, err
		}
		if version > newest {
			newest = version
		}
	}
	runtime.KeepAlive(buffer)
	if newest == 0 {
		return 0, errors.New("updateStoreUnverified")
	}
	return newest, nil
}

func checkPackageProcesses(ctx context.Context, otherFamilies ...string) error {
	family, err := currentFamily()
	if err != nil {
		return errors.New("updateStoreOccupancyUnknown")
	}
	families := map[string]bool{strings.ToLower(family): true}
	for _, other := range otherFamilies {
		families[strings.ToLower(other)] = true
	}
	executable, err := os.Executable()
	if err != nil {
		return errors.New("updateStoreOccupancyUnknown")
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return errors.New("updateStoreOccupancyUnknown")
	}
	defer windows.CloseHandle(snapshot)
	entries := make(map[uint32]windows.ProcessEntry32)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(entries) >= 16384 {
			return errors.New("updateStoreOccupancyUnknown")
		}
		entries[entry.ProcessID] = entry
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return errors.New("updateStoreOccupancyUnknown")
	}
	self := uint32(os.Getpid())
	for pid, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if pid == self || pid == 0 {
			continue
		}
		name := windows.UTF16ToString(entry.ExeFile[:])
		// WebView2 descendants belonging to this GUI are part of its own UI.
		if strings.EqualFold(name, "msedgewebview2.exe") && descendantOf(pid, self, entries) {
			continue
		}
		process, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if openErr != nil {
			if strings.EqualFold(name, filepath.Base(executable)) {
				return errors.New("updateStoreOccupancyUnknown")
			}
			continue
		}
		var size uint32 = 256
		buffer := make([]uint16, size)
		code, _, _ := getProcessFamily.Call(uintptr(process), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
		windows.CloseHandle(process)
		if code == 0 && families[strings.ToLower(windows.UTF16ToString(buffer))] {
			return errors.New("updateStoreOccupied")
		}
		if code != 0 && code != uintptr(windows.APPMODEL_ERROR_NO_PACKAGE) && strings.EqualFold(name, filepath.Base(executable)) {
			return errors.New("updateStoreOccupancyUnknown")
		}
	}
	return nil
}

func descendantOf(pid, parent uint32, entries map[uint32]windows.ProcessEntry32) bool {
	var childTime uint64 = ^uint64(0)
	for depth := 0; depth < 64 && pid != 0; depth++ {
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return false
		}
		var created, exited, kernel, user windows.Filetime
		err = windows.GetProcessTimes(process, &created, &exited, &kernel, &user)
		windows.CloseHandle(process)
		started := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
		if err != nil || started > childTime {
			return false
		}
		if pid == parent {
			return true
		}
		childTime = started
		entry, ok := entries[pid]
		if !ok || entry.ParentProcessID == pid {
			return false
		}
		pid = entry.ParentProcessID
	}
	return false
}
