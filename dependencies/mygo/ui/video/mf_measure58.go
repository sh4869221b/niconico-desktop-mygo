//go:build mygo_measure58

package video

var measure58Trace func(map[string]any)

// SetMeasure58Trace registers the optional HLS benchmark sink on the UI
// thread. Frame and Seek call it on that same thread.
func SetMeasure58Trace(trace func(map[string]any)) { measure58Trace = trace }
