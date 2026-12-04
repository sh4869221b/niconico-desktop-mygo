//go:build windows && (amd64 || arm64) && (!amd64 || mygo_nowebview || !mygo_auth_sta_diagnostic)

package video

func (*mfEngine) recordAuthNativeSize(uintptr, uint32, uint32) {}
