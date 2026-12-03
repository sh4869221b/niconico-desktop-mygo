//go:build (amd64 || arm64) && mygo_frameserver && mygo_mf_owned_fixture && !mygo_measure58

package video

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	ownedNotifyOnce sync.Once
	ownedNotifyVtbl [4]uintptr
)

// The fixture callback's allocation lasts until the owner and Media
// Foundation both drop their references. A shutdown error cannot make
// the owner free a callback that Media Foundation still holds.
func newOwnedNotify() uintptr {
	ownedNotifyOnce.Do(func() {
		ownedNotifyVtbl = [4]uintptr{
			syscall.NewCallback(ownedNotifyQueryInterface),
			syscall.NewCallback(ownedNotifyAddRef),
			syscall.NewCallback(ownedNotifyRelease),
			notifyVtbl[3],
		}
	})
	n, _, _ := procCoTaskMemAlloc.Call(3 * unsafe.Sizeof(uintptr(0)))
	if n != 0 {
		*(*uintptr)(cptr(n)) = uintptr(unsafe.Pointer(&ownedNotifyVtbl))
		*ownedNotifyRefs(n) = 1
	}
	return n
}

func ownedNotifyRefs(this uintptr) *uint32 {
	return (*uint32)(cptr(this + 2*unsafe.Sizeof(uintptr(0))))
}

func ownedNotifyQueryInterface(this, riid, out uintptr) uintptr {
	hr := notifyQueryInterface(this, riid, out)
	if hr == 0 {
		ownedNotifyAddRef(this)
	}
	return hr
}

func ownedNotifyAddRef(this uintptr) uintptr {
	return uintptr(atomic.AddUint32(ownedNotifyRefs(this), 1))
}

func ownedNotifyRelease(this uintptr) uintptr {
	refs := atomic.AddUint32(ownedNotifyRefs(this), ^uint32(0))
	if refs == 0 {
		procCoTaskMemFree.Call(this)
	}
	return uintptr(refs)
}
