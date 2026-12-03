//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package mfgpuownership

// Input describes one fixed-dimension generated stream. Its legacy handles
// carry a Go lifetime anchor. OpenSharedResource must finish before the
// Resource reference is dropped; the resulting interface owns its own ref.
type Input struct {
	Queue
	Width, Height int
	Resources     [Slots]*Resource
}

type Resource struct{ Handle, Texture uintptr }
