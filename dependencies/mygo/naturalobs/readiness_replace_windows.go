package naturalobs

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var setReadinessFileInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

// The receipt is staged beside its destination. With POSIX replacement,
// an existing delete-sharing reader keeps the old snapshot and a fresh
// open sees the new one.
func replaceReadiness(from, to string) error {
	fromPath, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	name, err := syscall.UTF16FromString(absolute)
	if err != nil {
		return err
	}

	const deleteAccess = 0x10000
	const fileRenameInfoEx = 22
	const replaceIfExists = 1
	const posixSemantics = 2
	share := uint32(syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE)
	handle, err := syscall.CreateFile(fromPath, deleteAccess, share, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)

	type renameInfo struct {
		flags     uint32
		root      syscall.Handle
		nameBytes uint32
		name      [1]uint16
	}
	var header renameInfo
	offset := int(unsafe.Offsetof(header.name))
	buffer := make([]byte, max(int(unsafe.Sizeof(header)), offset+2*len(name)))
	info := (*renameInfo)(unsafe.Pointer(&buffer[0]))
	info.flags = replaceIfExists | posixSemantics
	info.nameBytes = uint32(2 * (len(name) - 1))
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[offset])), len(name)), name)

	result, _, callErr := setReadinessFileInfo.Call(uintptr(handle), fileRenameInfoEx, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if result == 0 {
		return callErr
	}
	return nil
}
