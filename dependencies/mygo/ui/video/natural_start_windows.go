//go:build windows
package video
import "github.com/egoist/mygo/naturalobs"
func(e *mfEngine) NaturalGeneration()int64{return e.naturalGeneration}
func(e *mfEngine) naturalPublished(pts int64){if e.shown>=0&&e.ring[e.shown].surface!=nil{naturalobs.NaturalPublished(e.naturalGeneration,pts,e.ring[e.shown].surface.NativeID)}}
