//go:build (amd64 || arm64) && (!amd64 || !mygo_mfgpudiag || mygo_measure58 || mygo_measure60)

package video

type gpuOwner struct{ pts int64 }

func newOwnedNotify() uintptr            { return 0 }
func ownedNotifyRelease(uintptr) uintptr { return 0 }
func (*gpuOwner) heldTransfer()          {}
func (*gpuOwner) fail()                  {}
