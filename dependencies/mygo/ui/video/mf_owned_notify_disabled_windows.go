//go:build (amd64 || arm64) && (!mygo_frameserver || !mygo_mf_owned_fixture || mygo_measure58)

package video

func newOwnedNotify() uintptr    { return 0 }
func ownedNotifyRelease(uintptr) {}
