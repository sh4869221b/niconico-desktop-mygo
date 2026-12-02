package naturalobs
import("testing";"path/filepath";"os")
func naturalCandidate(t *testing.T)int64{
 t.Helper();gen:=NaturalOpen();NaturalPrepare(gen,0)
 NaturalBind(1,2,gen,true);NaturalPublished(gen,0,101)
 Media(1,2,0,true,true,false,true,false,true,true,true);Protocol(2,0,true,true,1);NaturalBind(1,2,gen,true)
 return gen
}
func naturalProgress(gen int64){
 NaturalPublished(gen,333333,102)
 Media(1,2,33333,true,true,true,true,false,true,true,true);Protocol(2,33333,true,true,1);NaturalBind(1,2,gen,true)
 NaturalRead(1,3,1,101);NaturalStats(1,3,1,Stats{ID:1,Shown:1,Hz:1000000,QPC:1000000,Refresh:1,SyncRefresh:1})
 NaturalRead(1,3,2,102);NaturalStats(1,3,2,Stats{ID:2,Shown:2,Hz:1000000,QPC:1033333,Refresh:2,SyncRefresh:2})
}
func TestNaturalStartNeedsPublicationAndPresentedProgression(t *testing.T){
 beginGateTest(t,"preflight")
 gen:=NaturalOpen();NaturalPrepare(gen,0);NaturalBind(1,2,gen,true)
 Media(1,2,0,true,true,false,true,false,true,true,true);Protocol(2,0,true,true,1);NaturalBind(1,2,gen,true)
 if NaturalCanArm(2,false){t.Fatal("zero clock without native frame accepted")}
 NaturalPublished(gen,0,101);if !NaturalCanArm(2,false)||NaturalCanArm(2,true){t.Fatal("paused candidate / playing verification contract")}
 naturalProgress(gen);if !live.diagnostic.Natural.Verified{t.Fatalf("real path model not verified %+v",live.diagnostic.Natural)}
 if !NaturalCanArm(2,true){t.Fatal("early verified playing start rejected")}
 DiagnosticLayout(2,true,false,true);Size(2,640,480);Geometry(2,testRect);DiagnosticBind(1);DiagnosticRender(1,3,1044,661)
 if !Arm(1,2)||live.diagnostic.PlaybackStartedAt!=live.diagnostic.ArmAt{t.Fatal("cannot arm during verified early progression")}
}
func TestEverySeekPathPoisonsNaturalGeneration(t *testing.T){
 for kind:=0;kind<4;kind++{t.Run(string(rune('A'+kind)),func(t *testing.T){beginGateTest(t,"preflight");gen:=naturalCandidate(t);naturalProgress(gen);NaturalSeek(gen,kind);if live.diagnostic.Natural.Verified||NaturalCanArm(2,true){t.Fatal("seek accepted")}})}
}
func TestNaturalRejectsRestoredReopenAndStaleSource(t *testing.T){
 beginGateTest(t,"preflight");old:=naturalCandidate(t);naturalProgress(old)
 fresh:=NaturalOpen();NaturalPrepare(fresh,13000000);Media(1,3,0,true,true,false,true,false,true,true,true);Protocol(3,0,true,true,1);NaturalBind(1,3,fresh,true)
 if NaturalCanArm(3,false)||live.diagnostic.Natural.Verified{t.Fatal("restored clock accepted")}
 newer:=NaturalOpen();NaturalPrepare(newer,0);Media(1,4,0,true,true,false,true,false,true,true,true);Protocol(4,0,true,true,1);NaturalBind(1,4,newer,true)
 NaturalBind(1,5,newer,true);if live.diagnostic.Natural.Invalid==""{t.Fatal("aliased source generation accepted")}
}
func TestNaturalRejectsClockAndBufferingDiscontinuity(t *testing.T){
 beginGateTest(t,"preflight");gen:=naturalCandidate(t);naturalProgress(gen)
 Media(1,2,3000000,true,true,true,true,false,true,true,true)
 if live.diagnostic.Natural.Invalid==""{t.Fatal("clock jump accepted")}
}
func TestNaturalRejectsForeignSurfaceAndLateFirstPTS(t *testing.T){
 beginGateTest(t,"preflight");naturalCandidate(t)
 NaturalRead(1,3,1,999);NaturalStats(1,3,1,Stats{ID:1,Shown:1,Hz:1000000,QPC:1,Refresh:1,SyncRefresh:1})
 if live.diagnostic.Natural.Presented!=0{t.Fatal("foreign surface attributed")}
 gen2:=NaturalOpen();NaturalPublished(gen2,30000000,201);Media(1,3,0,true,true,false,true,false,true,true,true);Protocol(3,0,true,true,1);NaturalBind(1,3,gen2,true)
 if live.diagnostic.Natural.Candidate{t.Fatal("late first decoded time accepted")}
}

func TestNaturalBufferingAfterAnchorInvalidatesTrial(t *testing.T){beginGateTest(t,"preflight");gen:=naturalCandidate(t);naturalProgress(gen);Media(1,2,50000,true,true,true,true,true,true,true,true);if live.diagnostic.Natural.Invalid!="playback_interrupted"{t.Fatal("buffering accepted")}}

func TestNaturalInitialHighIsExplicitDiagnosticSetting(t *testing.T){t.Setenv("MYGO_NATURAL_HIGH_START","1");beginGateTest(t,"preflight");if !NaturalHighStart(){t.Fatal("requested initial High missing")};_ = Stop();if NaturalHighStart(){t.Fatal("setting affected disabled observer")}}

func TestEarlyPlayingArmHasOnePreparationACK(t *testing.T){
 path:=filepath.Join(t.TempDir(),"arm.json");t.Setenv("MYGO_ARM_PATH",path);beginGateTest(t,"compare")
 preparedPaused();naturalProgress(live.natural.Current);DiagnosticLayout(2,true,false,true);Size(2,640,480);Geometry(2,testRect);DiagnosticBind(1);DiagnosticRender(1,3,1044,661)
 if !Arm(1,2){t.Fatal(live.diagnostic.ArmReason)}
 before,err:=os.ReadFile(path);if err!=nil{t.Fatal("no early-playing ACK",err)}
 Arm(1,2);after,err:=os.ReadFile(path);if err!=nil||string(before)!=string(after){t.Fatal("duplicate ACK after playing arm")}
}

func TestStaleGenerationCannotReplaceCurrentUISource(t *testing.T){
 beginGateTest(t,"preflight");old:=naturalCandidate(t);naturalProgress(old)
 Media(1,3,0,true,true,false,true,false,true,true,true);Protocol(3,0,true,true,1)
 gen:=NaturalOpen();NaturalPrepare(gen,0);NaturalPublished(gen,0,201);NaturalBind(1,3,gen,true)
 NaturalBind(1,2,old,true)
 if live.natural.Current!=gen||live.diagnostic.Natural.Source!=3{t.Fatal("stale source replaced current generation")}
}

func TestPausedPreparationDoesNotSpendPresentationProbeBudget(t *testing.T){
 beginGateTest(t,"preflight");naturalCandidate(t);calls:=0
 for i:=0;i<1000;i++{NaturalPresent(1,3,int64(i+1),true,func()Stats{calls++;return Stats{}})}
 if calls!=0||live.diagnostic.Natural.Queries!=0||live.diagnostic.Natural.Invalid!=""{t.Fatal("paused setup consumed probe budget")}
}
