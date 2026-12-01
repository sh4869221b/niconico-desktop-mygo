package naturalobs
import("testing";"path/filepath")
func TestComparisonEvidence(t *testing.T){
 if err:=legacyStart("phases",filepath.Join(t.TempDir(),"trace"));err!=nil{t.Fatal(err)};defer Stop()
 Protocol(2,0,true,true,1)
 Media(1,2,140000000,true,true,true,true,false,true,true,true)
 Protocol(2,140000000,true,true,1)
 rect:=[12]float32{8,138,706,471,47,138,628,471,0,0,706,471}
 Geometry(2,rect);d:=Drawing(1,1,1044,661)
 if !d.Comparison.FromStart||!d.Comparison.High||d.Comparison.Rate!=1||d.Comparison.Rect!=rect||d.Comparison.GeometryAt>d.At{t.Fatal(d)}
 Protocol(3,140000000,true,true,1);if LastGeometry().FromStart{t.Fatal("new source inherited start evidence")}
 Protocol(3,0,false,true,1);if LastGeometry().FromStart{t.Fatal("unconfirmed start")}
 Geometry(2,rect);if LastGeometry().GeometryAt!=0{t.Fatal("foreign source geometry")}
}
