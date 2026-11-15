package storeupdate

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	getStringBuffer  = combase.NewProc("WindowsGetStringRawBuffer")
	copyStringBuffer = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")
)

func (o *object) text(slot int) (string, error) {
	var handle uintptr
	if err := o.call(slot, uintptr(unsafe.Pointer(&handle))); err != nil {
		return "", err
	}
	defer windowsDeleteString.Call(handle)
	var size uint32
	pointer, _, _ := getStringBuffer.Call(handle, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 1024 || pointer == 0 {
		return "", errors.New("updateStoreUnverified")
	}
	buffer := make([]uint16, size)
	// Copy the bounded native string into Go-owned memory while its HSTRING lives.
	copyStringBuffer.Call(uintptr(unsafe.Pointer(&buffer[0])), pointer, uintptr(size)*2)
	return windows.UTF16ToString(buffer), nil
}

func updatePackages(updates *object, count uint32) ([]PackageVersion, error) {
	if count > 128 {
		return nil, errors.New("updateTooLarge")
	}
	packages := make([]PackageVersion, 0, count)
	for i := uint32(0); i < count; i++ {
		value, err := updatePackage(updates, i)
		if err != nil {
			return nil, err
		}
		packages = append(packages, value)
	}
	return packages, nil
}

func updatePackage(updates *object, index uint32) (PackageVersion, error) {
	var update, pkg, id *object
	if err := updates.call(6, uintptr(index), uintptr(unsafe.Pointer(&update))); err != nil {
		return PackageVersion{}, err
	}
	defer update.release()
	if err := update.call(6, uintptr(unsafe.Pointer(&pkg))); err != nil {
		return PackageVersion{}, err
	}
	defer pkg.release()
	if err := pkg.call(6, uintptr(unsafe.Pointer(&id))); err != nil {
		return PackageVersion{}, err
	}
	defer id.release()
	family, err := id.text(13) // IPackageId.FamilyName
	if err != nil {
		return PackageVersion{}, err
	}
	name, err := id.text(12) // IPackageId.FullName
	if err != nil {
		return PackageVersion{}, err
	}
	version, err := fullNameVersion(name)
	return PackageVersion{Family: family, Version: version}, err
}
