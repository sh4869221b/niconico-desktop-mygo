package naturalobs

// This state is read and written only on the existing UI thread.
type Comparison struct {
 Source int64
 ArmGeneration int64
 NaturalGeneration int64
 NaturalVerified bool
 High, FromStart bool
 Rate float64
 Rect [12]float32 // view, contained picture, danmaku; x,y,w,h in layout units
 GeometryAt int64
}
func Protocol(source, us int64, confirmed, high bool, rate float64) {
 if live==nil{return}
 if live.comparison.Source!=source {live.comparison=Comparison{Source:source}}
 p:=&live.comparison
 p.High,p.Rate=high,rate
 if confirmed && us>=0 && us<=2e6 {p.FromStart=true}
 diagnosticProtocol(source,high,rate)
}
func Geometry(source int64, rect [12]float32) {
 if live==nil || live.comparison.Source!=source{return}
 live.comparison.Rect=rect
 live.comparison.GeometryAt=live.now()
 diagnosticGeometry(source,rect)
}
func LastGeometry() Comparison {if live==nil{return Comparison{}};return live.comparison}
