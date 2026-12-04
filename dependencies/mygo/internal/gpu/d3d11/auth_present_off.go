//go:build windows && (!amd64 || mygo_nowebview || !mygo_auth_sta_diagnostic)

package d3d11

type authPresentTiming struct{}

func (*authPresentTiming) record(uintptr) {}
