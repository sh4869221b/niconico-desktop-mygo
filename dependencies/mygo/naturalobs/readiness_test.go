package naturalobs
import("testing";"path/filepath";"time";"os")
var testRect=[12]float32{8,138,706,471,47,138,628,471,0,0,706,471}
// Old recorder tests isolate their original gate with a virtual arm prerequisite.
// Generation zero cannot be created by Arm and is rejected by public validators.
func legacyStart(mode,path string)error{err:=Start(mode,path);if live!=nil{live.diagnostic.Armed=true;live.diagnostic.ArmValid=true};return err}
func beginGateTest(t *testing.T,purpose string){
 t.Helper();t.Setenv("MYGO_COMPARE_PURPOSE",purpose);t.Setenv("MYGO_COMPARE_FLAGS","7")
 t.Setenv("MYGO_READINESS_PATH",filepath.Join(t.TempDir(),"live.json"))
 if err:=Start("phases",filepath.Join(t.TempDir(),"trace.json"));err!=nil{t.Fatal(err)}
 // Synthetic test setup can fit in one Windows clock tick. Anchor the
 // fixture earlier so zero keeps its meaning of "no observation".
 live.origin = live.origin.Add(-time.Second)
 t.Cleanup(func(){_ = Stop()});BindPump()
}
func preparedPaused(){
 g:=&live.diagnostic;g.Armed,g.ArmValid=false,false
 if live.natural.Current>0{NaturalClosed(live.natural.Current)}
 Media(1,1,0,true,true,false,true,false,true,true,true);Protocol(1,0,true,false,1)
 gen:=NaturalOpen();NaturalPrepare(gen,0);NaturalPublished(gen,0,101)
 Media(1,2,0,true,true,false,true,false,true,true,true);Protocol(2,0,true,true,1);NaturalBind(1,2,gen,true)
 DiagnosticLayout(2,true,false,true);Size(2,640,480);Geometry(2,testRect)
 DiagnosticBind(1);DiagnosticRender(1,3,1044,661);DiagnosticDraw(1,3,1,1044,661,true)
}
func prepareArm(t *testing.T){t.Helper();preparedPaused();if !Arm(1,2){t.Fatal(live.diagnostic.ArmReason)}}
func TestCompareMediaGateUnchanged(t *testing.T){
 beginGateTest(t,"compare")
 positions:=[]int64{-1,0,20e6,134e6-1,134e6,138e6,240e6,244e6,244e6+1}
 for _,us:=range positions {for bits:=0;bits<128;bits++ {
  live.diagnostic.Armed,live.diagnostic.ArmValid=true,true // arrange prerequisite
  host,source:=int64(1),int64(2);if bits&1==0{host=0};if bits&2==0{source=0}
  target,confirmed,playing,ready,buffer:=bits&4!=0,bits&8!=0,bits&16!=0,bits&32!=0,bits&64!=0
  live.active=false;Media(host,source,us,target,confirmed,playing,ready,buffer,true,true,true)
  expected:=host>0&&source>0&&target&&confirmed&&playing&&ready&&!buffer&&us>=134e6&&us<=244e6
  if live.active!=expected{t.Fatalf("gate changed us=%d bits=%d",us,bits)}
 }}
}
func TestArmRejectsIncompletePreparation(t *testing.T){
 beginGateTest(t,"preflight")
 cases:=[]struct{name string;breakIt func(*readinessState)}{
  {"playing",func(g *readinessState){g.Last.Input.Playing=true}},
  {"unconfirmed",func(g *readinessState){g.Last.Input.Confirmed=false}},
  {"not_ready",func(g *readinessState){g.Last.RawReady=false}},
  {"preparing",func(g *readinessState){g.Last.Preparing=true}},
  {"buffering",func(g *readinessState){g.Last.Input.Buffering=true}},
  {"high",func(g *readinessState){g.Last.High=false}},
  {"candidate",func(g *readinessState){naturalBad(naturalProof(live.natural.Current),"no_candidate")}},
  {"seek",func(g *readinessState){NaturalSeek(live.natural.Current,1)}},
  {"confirmed_start",func(g *readinessState){g.Last.FromStart=false}},
  {"position",func(g *readinessState){g.Last.Input.MediaUS=2000001}},
  {"flags",func(g *readinessState){g.Last.Input.Flags=2}},
  {"layout",func(g *readinessState){g.Last.LayoutOK=false}},
  {"rate",func(g *readinessState){g.Last.Rate=1.25}},
  {"video_size",func(g *readinessState){g.Last.VideoW=320}},
  {"client_size",func(g *readinessState){g.LastTargetRenderer.W=999}},
  {"renderer",func(g *readinessState){g.LastTargetRenderer.RendererHost=99}},
  {"geometry",func(g *readinessState){g.Last.Rect[2]=0}},
 }
 for _,tc:=range cases{t.Run(tc.name,func(t *testing.T){preparedPaused();tc.breakIt(&live.diagnostic);if Arm(1,2)||live.diagnostic.Ready||live.diagnostic.StableSince!=0{t.Fatal("incomplete preparation accepted")}})}
}
func TestPreparationAndArmedWaitHaveNoDeadlineOrExposure(t *testing.T){
 beginGateTest(t,"preflight")
 for i:=0;i<6;i++{live.origin=live.origin.Add(-time.Minute);Media(1,2,50000000,true,true,true,true,false,true,true,true);Protocol(2,50000000,true,true,1)}
 if len(live.rows)!=0||live.diagnostic.PlaybackStartedAt!=0||live.diagnostic.Ready{t.Fatal("preparation counted")}
 prepareArm(t);live.origin=live.origin.Add(-5*time.Minute)
 Media(1,2,0,true,true,false,true,false,true,true,true)
 if live.diagnostic.PlaybackStartedAt!=0||live.diagnostic.MeasurementAt!=0||live.diagnostic.StableSince!=0||live.diagnostic.Ready{t.Fatal("paused armed wait counted")}
 Media(1,2,100000,true,true,true,true,false,true,true,true)
 if live.diagnostic.PlaybackStartedAt<=live.diagnostic.ArmAt+int64(4*time.Minute){t.Fatal("watchdog started during preparation")}
 if live.diagnostic.MeasurementAt!=0||live.diagnostic.Ready{t.Fatal("no rows but measurement passed")}
}
func TestArmInvalidatedByChangedPreparation(t *testing.T){
 beginGateTest(t,"preflight");prepareArm(t)
 DiagnosticSeek(2,0);if live.diagnostic.ArmValid{t.Fatal("seek after arm retained validity")}
 prepareArm(t);r:=testRect;r[2]++;Geometry(2,r);if live.diagnostic.ArmValid{t.Fatal("geometry changed after arm")}
 prepareArm(t);Media(1,3,0,true,true,false,true,false,true,true,true);if live.diagnostic.ArmValid{t.Fatal("source changed after arm")}
 prepareArm(t);Media(1,2,0,true,true,false,true,false,false,true,false);if live.diagnostic.ArmValid{t.Fatal("flags changed after arm")}
}
func TestMainStudyClockIsIndependentOfPreparation(t *testing.T){
 beginGateTest(t,"compare");live.origin=live.origin.Add(-10*time.Minute);prepareArm(t)
 for us:=int64(0);us<=245e6;us+=100000{
  Media(1,2,us,true,true,true,true,false,true,true,true)
  if live.active!=(us>=134e6&&us<=244e6){t.Fatalf("arm time shifted study media clock %d",us)}
 }
}
func TestRejectedGateStillExplainsNoRows(t *testing.T){
 beginGateTest(t,"preflight")
 for i:=0;i<8;i++{Media(1,2,int64(i)*100000,true,false,true,true,false,true,true,true);Protocol(2,int64(i)*100000,false,true,1);DiagnosticLayout(2,true,false,true);Size(2,640,480);DiagnosticBind(99);DiagnosticRender(99,3,1044,661);DiagnosticDraw(99,3,int64(i+1),1044,661,true);DiagnosticSubmitSite(99);TagGPU(99,3,int64(i+1))}
 g:=live.diagnostic;if len(live.rows)!=0||g.Reject[3]!=8||g.RenderCalls!=8||g.WatchingSubmits!=0||g.Ready{t.Fatal("zero record not explained")}
}
func TestPreflightWire(t *testing.T){
 t.Setenv("MYGO_COMPARE_PURPOSE","preflight");t.Setenv("MYGO_COMPARE_FLAGS","7");t.Setenv("MYGO_READINESS_PATH",filepath.Join(t.TempDir(),"live.json"))
 path:=os.Getenv("MYGO_PREFLIGHT_TEST_WIRE");if path==""{path=filepath.Join(t.TempDir(),"wire.json")}
 if err:=Start("phases",path);err!=nil{t.Fatal(err)};defer Stop();BindPump()
 live.origin=live.origin.Add(-10*time.Minute);prepareArm(t);live.origin=live.origin.Add(-5*time.Minute)
 tags:=make([]GPUFrame,0,65)
 for i:=0;i<65;i++{
  live.origin=live.origin.Add(-100*time.Millisecond);us:=int64(i)*100000
  NaturalPublished(live.natural.Current,us*10,uint64(101+i%3))
  Media(1,2,us,true,true,true,true,false,true,true,true);Protocol(2,us,true,true,1);NaturalBind(1,2,live.natural.Current,true)
  DiagnosticLayout(2,true,false,true);Size(2,640,480);Geometry(2,testRect)
  DiagnosticBind(1);DiagnosticRender(1,3,1044,661);h:=HostFrame(1)
  ActivityEvent(2,"panel",0);ActivityEvent(2,"highlight",int64(i));ActivityEvent(2,"color",0);ActivityEvent(2,"marker",0);ActivityEvent(2,"auto_scroll",0);ActivityEvent(2,"overlay",0);ActivityEvent(2,"labels",1);ActivityViewport(2,i,i+8,false)
 Poll(0,true,us*10);Count(Panel,true);Count(Scroll,true);Count(Overlay,true);Labels(1)
  tags=append(tags,TagGPU(1,3,int64(i+1)));DiagnosticDraw(1,3,int64(i+1),1044,661,true)
  NaturalRead(1,3,int64(i+1),uint64(101+i%3))
  d:=Drawing(1,int64(i+1),1044,661);DiagnosticSubmitSite(1)
  Submit(1,3,int64(i+1),d,true,0,func()Stats{s:=Stats{ID:uint32(i+1),Hz:1000000};if i>=2{s.Shown=uint32(i-1);s.Refresh=uint32(i-1);s.SyncRefresh=s.Refresh;s.QPC=1000000+int64(i-2)*100000};return s})
  if i>=2{GPUResult(tags[i-2],700,1000000)};h.End()
 }
 if !live.diagnostic.Ready||live.diagnostic.MeasurementAt<live.diagnostic.ArmAt+int64(4*time.Minute){t.Fatal("preparation leaked into measured duration")}
}

func TestFullTrialArmReceiptStopsBeforePlayback(t *testing.T){
 path:=filepath.Join(t.TempDir(),"arm.json");t.Setenv("MYGO_ARM_PATH",path)
 beginGateTest(t,"compare");prepareArm(t)
 before,err:=os.ReadFile(path);if err!=nil{t.Fatal("no preparation ACK",err)}
 Media(1,2,100000,true,true,true,true,false,true,true,true)
 if live.diagnostic.PlaybackStartedAt==0{t.Fatal("no start event")}
 Arm(1,2)
 after,err:=os.ReadFile(path);if err!=nil||string(before)!=string(after){t.Fatal("arm ACK was written after playback began")}
}
