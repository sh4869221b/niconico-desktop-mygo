package main
import (
 "testing"
 "time"
 "image"
 "path/filepath"
 "github.com/egoist/mygo/ui"
 "github.com/egoist/mygo/naturalobs"
)
func TestComparisonUsesRealPlayerControls(t *testing.T){
 if err:=naturalobs.Start("phases",filepath.Join(t.TempDir(),"trace.json"));err!=nil{t.Fatal(err)}
 defer naturalobs.Stop()
 stream,err:=ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0,0,640,480))});if err!=nil{t.Fatal(err)};defer stream.Close()
 comments:=[]timedComment{{Body:"VISIBLE",VposMs:1000},{Body:"NEXT",VposMs:2000}}
 n:=&nativePlayer{stream:stream,recorded:true,showComments:true,allComments:comments,commentRows:[]int{0,1},comments:makeDanmakuCues(comments)}
 b:=&browser{playbackPath:filepath.Join(t.TempDir(),"playback.json")};p:=&playerWindow{native:n}
 v:=ui.NewTester(func(c *ui.Context){b.drawPlayer(p,c)},1044,661)
 stream.Seek(time.Second);stream.Pause();v.Frame();v.Frame();v.Frame()
 on:=naturalobs.LastGeometry().Rect
 activityOn:=naturalobs.ActivitySnapshot();if activityOn.OverlayCalls==0||activityOn.OverlayLabels==0{t.Fatal("actual danmaku activity missing",activityOn)}
 stream.Play();v.Frame();if naturalobs.LastGeometry().Rect!=on{t.Fatal("ordinary Play changed prepared geometry")};stream.Pause();v.Frame()
 if on[2]<=0||on[3]<=0 {t.Fatal("missing actual video rectangle",on)}
 if err:=v.Click("弾幕を表示");err!=nil{t.Fatal(err)}
 if err:=v.Click("追従を停止");err!=nil{t.Fatal(err)}
 v.Frame();off:=naturalobs.LastGeometry().Rect
 activityOff:=naturalobs.ActivitySnapshot();for i:=0;i<3;i++{v.Frame()};afterOff:=naturalobs.ActivitySnapshot();if afterOff.OverlayCalls!=activityOff.OverlayCalls||afterOff.OverlayLabels!=activityOff.OverlayLabels{t.Fatal("OFF emitted danmaku",afterOff)}
 if n.showComments||!n.follow.manual||n.hideCommentPanel||!v.HasText("VISIBLE"){t.Fatal("wrong OFF condition")}
 if on!=off{t.Fatalf("geometry changed: %v -> %v",on,off)}
 if err:=v.Click("弾幕を表示");err!=nil{t.Fatal(err)}
 if err:=v.Click("再生位置に追従");err!=nil{t.Fatal(err)}
 v.Frame();if !n.showComments||n.follow.manual||naturalobs.LastGeometry().Rect!=on{t.Fatal("ON not restored")}
 if err:=v.Click("コメント一覧");err!=nil{t.Fatal(err)}
 v.Frame();if naturalobs.LastGeometry().Rect==on{t.Fatal("hiding panel should change geometry")}
 t.Logf("on/off/on video geometry %v; hiding panel %v",on,naturalobs.LastGeometry().Rect)
}

func TestDiagnosticArmShortcutEntry(t *testing.T){
 t.Setenv("MYGO_COMPARE_PURPOSE","compare")
 if err:=naturalobs.Start("phases",filepath.Join(t.TempDir(),"trace"));err!=nil{t.Fatal(err)};defer naturalobs.Stop()
 naturalobs.Media(1,1,0,true,true,false,true,false,true,true,true);naturalobs.Protocol(1,0,true,false,1)
 gen:=naturalobs.NaturalOpen();naturalobs.NaturalPrepare(gen,0);naturalobs.NaturalPublished(gen,0,101)
 naturalobs.Media(1,2,0,true,true,false,true,false,true,true,true);naturalobs.Protocol(2,0,true,true,1);naturalobs.NaturalBind(1,2,gen,true)
 naturalobs.DiagnosticLayout(2,true,false,true);naturalobs.Size(2,640,480)
 naturalobs.Geometry(2,[12]float32{8,138,706,471,47,138,628,471,0,0,706,471})
 naturalobs.DiagnosticBind(1);naturalobs.DiagnosticRender(1,3,1044,661)
 v:=ui.NewTester(func(c *ui.Context){ui.Text(c,"unchanged player content");diagnosticArmShortcut(c,1,2)},1044,661)
 v.Key(ui.Ctrl|ui.Alt,ui.KeyF9)
 armed,valid,generation:=naturalobs.ArmStatus();if !armed||!valid||generation!=1{t.Fatal("actual shortcut did not arm")}
 if !v.HasText("unchanged player content"){t.Fatal("diagnostic shortcut changed content")}
 v.Key(ui.Ctrl|ui.Alt,ui.KeyF9);_,_,next:=naturalobs.ArmStatus();if next!=1{t.Fatal("duplicate arm changed generation")}
}

func TestDiagnosticActivityThroughFollowButtonsClockAndManualScroll(t *testing.T){
 if err:=naturalobs.Start("phases",filepath.Join(t.TempDir(),"trace"));err!=nil{t.Fatal(err)};defer naturalobs.Stop()
 n:=&nativePlayer{naturalSource:42,selectedComment:-1}
 for i:=0;i<200;i++{n.allComments=append(n.allComments,timedComment{Body:"synthetic comment",VposMs:int64(i)*1000})}
 n.applyCommentNG(nil);b:=&browser{playbackPath:filepath.Join(t.TempDir(),"prefs")};at:=30*time.Second
 v:=ui.NewTester(func(c *ui.Context){b.drawNativeComments(c,n,at)},400,320)
 a:=naturalobs.ActivitySnapshot();if a.Source!=42||a.AutoScrollRequests==0||a.HighlightEvaluations==0||a.HighlightedRows==0||a.MarkerRows==0{t.Fatalf("ON activity missing %+v",a)}
 if err:=v.Click("追従を停止");err!=nil{t.Fatal(err)}
 a=naturalobs.ActivitySnapshot();first,last:=n.commentList.Visible()
 for _,next:=range []time.Duration{31*time.Second,90*time.Second,5*time.Second}{at=next;v.Frame()}
 z:=naturalobs.ActivitySnapshot()
 if z.AutoScrollRequests!=a.AutoScrollRequests||z.HighlightEvaluations!=a.HighlightEvaluations||z.HighlightedRows!=a.HighlightedRows||z.MarkerRows!=a.MarkerRows{t.Fatalf("OFF counters advanced %+v -> %+v",a,z)}
 if !z.Manual||z.FirstVisible!=first||z.LastVisible!=last{t.Fatal("OFF viewport changed",z)}
 v.Scroll(250,180,0,120);v.Frame();z=naturalobs.ActivitySnapshot()
 if z.ManualScrollInputs<=a.ManualScrollInputs||z.ViewportChanges<=a.ViewportChanges{t.Fatal("manual scroll not observed",z)}
 at=120*time.Second;v.Frame()
 if err:=v.Click("再生位置に追従");err!=nil{t.Fatal(err)}
 z=naturalobs.ActivitySnapshot();if z.AutoScrollRequests<=a.AutoScrollRequests||z.HighlightEvaluations<=a.HighlightEvaluations||z.MarkerRows<=a.MarkerRows{t.Fatal("ON did not resume counters",z)}
}
