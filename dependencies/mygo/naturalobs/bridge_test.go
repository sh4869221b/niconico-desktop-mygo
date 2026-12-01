package naturalobs
import("testing";"encoding/json";"strings";"os";"path/filepath";"unsafe";"runtime")
func bridgeFake(t *testing.T){
 t.Helper();runtime.LockOSThread();t.Cleanup(runtime.UnlockOSThread);oldI,oldS,oldQ:=bridgeIdentityRead,bridgeStampRead,bridgeQPCRead;t.Cleanup(func(){bridgeIdentityRead,bridgeStampRead,bridgeQPCRead=oldI,oldS,oldQ})
 bridgeIdentityRead=func()bridgeIdentity{return bridgeIdentity{PID:123,TID:currentID(),ProcessCreated:133000000000000001,ThreadCreated:133000000000000002,Frequency:10000000,OK:true}}
 var owner *session
 bridgeStampRead=func(bool)bridgeStamp{if live!=nil{owner=live};return bridgeStamp{QPC:9007199254740993+owner.now()/100,TID:currentID(),OK:true}}
 bridgeQPCRead=func()(int64,bool){v:=bridgeStampRead(true);return v.QPC,v.OK}
}
func TestBridgeOffMakesNoAdditionalNativeQueries(t *testing.T){
 bridgeFake(t);calls:=0;bridgeStampRead=func(bool)bridgeStamp{calls++;return bridgeStamp{}};bridgeIdentityRead=func()bridgeIdentity{calls++;return bridgeIdentity{}}
 acquisitionTestStart(t);finishAcquisition(t,1,101,1,1001,8,0);finishAcquisition(t,1,101,1,1001,9,0);_ = Stop()
 if calls!=0{t.Fatal("disabled bridge calls native probes",calls)}
}
func TestBridgeBothRolesBothOperationsPreserveAcq1(t *testing.T){
 bridgeFake(t);t.Setenv("MYGO_ACQUIRE_CLOCK","qpc");acquisitionTestStart(t)
 for _,role:=range []int{1,2}{for _,op:=range []int{8,9}{x:=AcquisitionBegin(role,101,1,uintptr(1000+role),op,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102);e:=live.acquisition.Report.Rows[len(live.acquisition.Report.Rows)-1];if !e.BridgeValid||e.HRESULT!=0x102||e.Class!="WAIT_TIMEOUT"||e.QPCEnter<=0||e.QPCReturn<e.QPCEnter||e.TIDEnter!=live.thread||e.TIDReturn!=live.thread{t.Fatal(e)}}}
 b:=acquisitionSnapshot(live).Bridge;if b.Invalid!=0||b.Attempts!=4||b.Failures!=0||b.Frequency!=10000000||len(b.Nonce)!=32{t.Fatal(b)}
 t.Logf("event size %d buffer bytes %d",unsafe.Sizeof(AcquisitionEvent{}),uintptr(acquisitionCapacity)*unsafe.Sizeof(AcquisitionEvent{}))
}
func TestBridgeRejectsWrongTIDFailedQPCReversedClockAndRebinding(t *testing.T){
 b:=BridgeReport{Mode:"qpc",Bound:true,TID:10};good:=AcquisitionEvent{NativeCalls:1,QPCEnter:100,QPCReturn:200,TIDEnter:10,TIDReturn:10,QPCEnterOK:true,QPCReturnOK:true}
 bridgeCheck(&b,&good);if !good.BridgeValid{t.Fatal(good)}
 for i:=0;i<5;i++{e:=good;switch i{case 0:e.TIDReturn=11;case 1:e.QPCEnterOK=false;case 2:e.QPCReturn=99;case 3:e.NativeCalls=0;case 4:e.TIDEnter=0};bridgeCheck(&b,&e);if e.BridgeValid{t.Fatal("bad bracket accepted",i)}}
 bridgeFake(t);t.Setenv("MYGO_ACQUIRE_CLOCK","qpc");acquisitionTestStart(t);BindPump();if live.acquisition.Report.Bridge.Invalid==0{t.Fatal("lifetime silently rebound")}
}
func TestBridgeRejectsReusedTIDOrChangedFrequencyAtClose(t *testing.T){
 for _,frequency:=range []bool{false,true}{t.Run("identity",func(t *testing.T){bridgeFake(t);t.Setenv("MYGO_ACQUIRE_CLOCK","qpc");acquisitionTestStart(t);old:=bridgeIdentityRead;bridgeIdentityRead=func()bridgeIdentity{i:=old();if frequency{i.Frequency++}else{i.ThreadCreated++};return i};b:=acquisitionSnapshot(live).Bridge;if b.Invalid==0{t.Fatal("stale lifetime/frequency accepted")}})}
}
func TestBridgeWirePreservesExactLargeIntegers(t *testing.T){
 bridgeFake(t);t.Setenv("MYGO_ACQUIRE_CLOCK","qpc");acquisitionTestStart(t);x:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102)
 path:=os.Getenv("MYGO_BRIDGE_TEST_WIRE");if path==""{path=filepath.Join(t.TempDir(),"wire.json")};live.file.Close();f,err:=os.Create(path);if err!=nil{t.Fatal(err)};live.file=f
 if err:=Stop();err!=nil{t.Fatal(err)};data,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)}
 var doc struct{Acquisition AcquisitionReport};if err:=json.Unmarshal(data,&doc);err!=nil{t.Fatal(err)}
 if !strings.Contains(string(data),`"ProcessCreated":"133000000000000001"`)||doc.Acquisition.Bridge.Frequency!=10000000||!doc.Acquisition.Rows[0].BridgeValid{t.Fatal("wire precision/validity lost")}
}
func TestBridgeHotPathHasNoAllocation(t *testing.T){
 bridgeFake(t);t.Setenv("MYGO_ACQUIRE_CLOCK","qpc");acquisitionTestStart(t)
 a:=testing.AllocsPerRun(100,func(){x:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102)});if a!=0{t.Fatal(a)}
}
func TestBridgeInvalidModeRequiresBoundary(t *testing.T){
 for _,mode:=range []string{"wrong","qpc"}{s:=&session{};t.Setenv("MYGO_ACQUIRE_CLOCK",mode);if bridgeConfigure(s)==nil{t.Fatal("invalid mode accepted")}}
}

func TestBridgeOffOnAcquisitionSemanticParity(t *testing.T){
 bridgeFake(t)
 var reference string
 for _,mode:=range []string{"off","qpc"}{
  t.Setenv("MYGO_ACQUIRE_CLOCK",mode);acquisitionTestStart(t)
  for _,role:=range []int{1,2}{for _,op:=range []int{8,9}{for _,hr:=range []uintptr{0,0x102,0x80,0x80004005,1}{finishAcquisition(t,role,101,1,uintptr(1000+role),op,hr)}}}
  raw,_:=json.Marshal(live.acquisition.Report.Rows);var rows []map[string]any;if err:=json.Unmarshal(raw,&rows);err!=nil{t.Fatal(err)}
  for _,row:=range rows{for _,field:=range []string{"GoEnterBeforeQPC","GoReturnAfterQPC","GoEnterOK","GoReturnOK","QPCEnter","QPCReturn","TIDEnter","TIDReturn","QPCEnterOK","QPCReturnOK","BridgeValid","OuterEnter","NativeEnter","NativeReturn","OuterExit","PriorAcquiredAt","PriorReleasedAt"}{delete(row,field)}}
  data,_:=json.Marshal(rows);if mode=="off"{reference=string(data)}else if string(data)!=reference{t.Fatal("bridge changes acquisition identity, outcome, counts or ownership semantics")};_ = Stop()
 }
}

func TestBridgeNewReadBracketsAndIndependentProbeFailure(t *testing.T){
 bridgeFake(t);t.Setenv("MYGO_ACQUIRE_CLOCK","qpc");acquisitionTestStart(t)
 x:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102)
 e:=live.acquisition.Report.Rows[0];b:=live.acquisition.Report.Bridge
 if b.Method!="qpc-go-qpc-v3"||!b.BeginRead.OK||!e.GoEnterOK||!e.GoReturnOK||e.GoEnterBeforeQPC>e.QPCEnter||e.GoReturnAfterQPC<e.QPCReturn{t.Fatal("new ordered sample missing",b,e)}
 bridgeQPCRead=func()(int64,bool){return 0,false}
 x=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102)
 e=live.acquisition.Report.Rows[1]
 if !e.BridgeValid||live.acquisition.Report.Bridge.Failures!=0||live.acquisition.Report.Bridge.ReadFailures!=1{t.Fatal("Go read failure confused with raw native evidence",e)}
}
