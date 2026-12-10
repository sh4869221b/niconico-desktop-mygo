//go:build mygo_experiment_mpv

package device

// MPVAdapter contains only device IDs. LUID is retained as hex to avoid JSON
// number precision loss. The zero value means the device was not identified.
type MPVAdapter struct {
	LUID           string
	Vendor, Device uint32
	Software       bool
}
