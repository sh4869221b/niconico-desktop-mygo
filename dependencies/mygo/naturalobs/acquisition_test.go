package naturalobs
import("testing";"time";"encoding/json";"bytes";"path/filepath";"os")
func acquisitionTestStart(t *testing.T){t.Helper();t.Setenv("MYGO_ACQUIRE_OBSERVE","boundary");beginGateTest(t,"compare");live.active=true;live.media=140000000;live.source=2;live.host=1;live.diagnostic.Armed=true;live.diagnostic.ArmValid=true}
func finishAcquisition(t *testing.T,role int,surface uint64,gen int64,obj uintptr,op int,hr uintptr)AcquisitionEvent{
 t.Helper();x:=AcquisitionBegin(role,surface,gen,obj,op,0,100,1,3,7)
 if !AcquisitionNativePending(obj,op){t.Fatal("missing pending boundary")};AcquisitionNativeEnter();live.origin=live.origin.Add(-time.Millisecond);AcquisitionNativeReturn();x.End(hr)
 return live.acquisition.Report.Rows[len(live.acquisition.Report.Rows)-1]
}
func TestAcquisitionClassifiesAllRawOutcomesWithoutChangingReturn(t *testing.T){
 for _,tc:=range []struct{hr uintptr;want string}{{0,"S_OK"},{0x102,"WAIT_TIMEOUT"},{0x80,"WAIT_ABANDONED"},{0x80004005,"HRESULT_FAILURE"},{1,"OTHER_NONZERO"}}{t.Run(tc.want,func(t *testing.T){acquisitionTestStart(t);e:=finishAcquisition(t,AcqWriter,101,1,1001,8,tc.hr);if e.HRESULT!=uint32(tc.hr)||e.Class!=tc.want||e.NativeCalls!=1||e.NativeEnter<e.OuterEnter||e.NativeReturn<e.NativeEnter||e.OuterExit<e.NativeReturn{t.Fatal(e)};if tc.hr!=0&&live.acquisition.Surfaces[0].OwnerRole!=0{t.Fatal("non-S_OK became ownership")}})}
}
func TestAcquisitionOwnershipMatchesAcrossDevicePointers(t *testing.T){
 acquisitionTestStart(t);a:=finishAcquisition(t,1,101,1,1001,8,0);r:=finishAcquisition(t,1,101,1,1001,9,0)
 b:=finishAcquisition(t,2,101,0,2001,8,0);z:=finishAcquisition(t,2,0,0,2001,9,0)
 if a.Generation!=1||r.PriorAcquireSeq!=a.Seq||b.PriorReleaseSeq!=r.Seq||b.Generation!=1||z.Surface!=101||z.PriorAcquireSeq!=b.Seq||!z.MatchedSurface||!z.LedgerKnown{t.Fatal(a,r,b,z)}
 data,err:=json.Marshal(live.acquisition.Report);if err!=nil||bytes.Contains(data,[]byte("Writer"))||bytes.Contains(data,[]byte("Reader")){t.Fatal("private pointer state escaped",err)}
}
func TestAcquisitionUnmatchedAndStaleGenerationNeverProveOwnership(t *testing.T){
 acquisitionTestStart(t);e:=finishAcquisition(t,2,999,0,2001,8,0);if e.MatchedSurface||e.LedgerKnown{t.Fatal(e)}
 finishAcquisition(t,1,101,1,1001,8,0);e=finishAcquisition(t,1,101,2,1001,9,0);if e.MatchedSurface||e.LedgerKnown{t.Fatal("stale generation accepted",e)}
}
func TestAcquisitionMissingBoundaryAndReleaseFailureAreExplicit(t *testing.T){
 acquisitionTestStart(t);x:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);x.End(0)
 if live.acquisition.Report.BoundaryMissing!=1{t.Fatal("missing boundary hidden")}
 finishAcquisition(t,1,101,1,1001,9,0x80004005);if live.acquisition.Surfaces[0].Known{t.Fatal("failed release became known")}
}
func TestAcquisitionBoundsAndOptIn(t *testing.T){
 acquisitionTestStart(t);live.acquisition.Report.Rows=make([]AcquisitionEvent,0,1)
 finishAcquisition(t,1,101,1,1001,8,0);x:=AcquisitionBegin(1,101,1,1001,9,0,0,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0)
 if live.acquisition.Report.Total!=2||live.acquisition.Report.Dropped!=1{t.Fatal("unbounded rows")}
 for i:=range live.acquisition.Surfaces{live.acquisition.Surfaces[i].ID=uint64(i+1);live.acquisition.Surfaces[i].Generation=1}
 x=AcquisitionBegin(1,1000,1,1001,8,0,100,1,3,7);x.End(0);if live.acquisition.Report.SurfaceMisses==0{t.Fatal("surface overflow hidden")}
 _=Stop();t.Setenv("MYGO_ACQUIRE_OBSERVE","off");if err:=Start("phases",filepath.Join(t.TempDir(),"off.json"));err!=nil{t.Fatal(err)}
 if AcquisitionBegin(1,1,1,1,8,0,100,1,1,1).Seq!=0||live.acquisition!=nil{t.Fatal("opt-out observed")}
}
func TestAcquisitionEncodesActualWire(t *testing.T){
 path:=os.Getenv("MYGO_ACQ_TEST_WIRE");if path==""{path=filepath.Join(t.TempDir(),"wire")}
 t.Setenv("MYGO_ACQUIRE_OBSERVE","boundary");t.Setenv("MYGO_COMPARE_PURPOSE","compare");if err:=Start("phases",path);err!=nil{t.Fatal(err)};live.active=true;live.media=140000000;live.diagnostic.Armed=true;live.diagnostic.ArmValid=true;t.Cleanup(func(){_ = Stop()})
 finishAcquisition(t,1,101,1,1001,8,0);finishAcquisition(t,1,101,1,1001,9,0);finishAcquisition(t,2,101,0,2001,8,0x102)
 if err:=Stop();err!=nil{t.Fatal(err)};b,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)};var d struct{Acquisition AcquisitionReport};if json.Unmarshal(b,&d)!=nil||d.Acquisition.Total!=3||len(d.Acquisition.Rows)!=3{t.Fatal("wire mismatch")}
}

func TestAcquisitionHotPathHasNoAllocationAndWrongNativeIdentityIsNotMatched(t *testing.T){
 acquisitionTestStart(t)
 x:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7)
 if AcquisitionNativePending(9999,8)||AcquisitionNativePending(1001,9){t.Fatal("foreign native boundary matched")}
 AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102)
 allocs:=testing.AllocsPerRun(100,func(){x:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102)})
 if allocs!=0{t.Fatal("hot path allocates",allocs)}
}
func TestAcquisitionNestedAttemptsAreBoundedAndExplicit(t *testing.T){
 acquisitionTestStart(t);outer:=AcquisitionBegin(1,101,1,1001,8,0,100,1,3,7);AcquisitionNativeEnter()
 inner:=AcquisitionBegin(2,101,0,2001,8,0,100,1,3,7);AcquisitionNativeEnter();AcquisitionNativeReturn();inner.End(0x102)
 AcquisitionNativeReturn();outer.End(0x102)
 if live.acquisition.Report.PendingConflicts==0||live.acquisition.Depth!=0||!live.acquisition.Report.Rows[0].Nested{t.Fatal("nested boundary was silently matched")}
}

func TestAcquisitionReusedNativePointerCannotReleaseOldSurface(t *testing.T){
 acquisitionTestStart(t)
 finishAcquisition(t,1,101,1,1001,8,0);finishAcquisition(t,1,101,1,1001,9,0)
 finishAcquisition(t,2,101,0,2001,8,0);finishAcquisition(t,2,0,0,2001,9,0)
 finishAcquisition(t,1,102,2,1002,8,0);finishAcquisition(t,1,102,2,1002,9,0)
 finishAcquisition(t,2,102,0,2001,8,0);e:=finishAcquisition(t,2,0,0,2001,9,0)
 if e.Surface!=102||e.Generation!=2||live.acquisition.Report.PointerRebindings==0{t.Fatal("recycled pointer aliased old resource",e)}
}

func TestAcquisitionWriterUsesObservedHostNotAssumedBinding(t *testing.T){
 acquisitionTestStart(t);gen:=NaturalOpen();proof:=naturalProof(gen);proof.Source,proof.Host=2,1
 for _,host:=range []int64{0,7}{live.currentHost=host;x:=AcquisitionBegin(1,101,gen,1001,8,0,100,0,0,0);AcquisitionNativeEnter();AcquisitionNativeReturn();x.End(0x102);e:=live.acquisition.Report.Rows[len(live.acquisition.Report.Rows)-1];if e.Host!=host{t.Fatal("host inferred from stale binding",e)}}
}
