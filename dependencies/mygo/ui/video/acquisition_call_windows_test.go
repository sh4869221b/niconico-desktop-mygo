//go:build windows && (amd64 || arm64)
package video
import("testing";"runtime";"syscall";"unsafe";"path/filepath";"os";"encoding/json";"github.com/egoist/mygo/naturalobs")
var acquisitionTestResult uintptr
var acquisitionTestKey,acquisitionTestTimeout uintptr
var acquisitionTestTable [10]uintptr
var acquisitionTestObject struct{VTable *[10]uintptr}
// One callback for the package, never allocated per frame or attempt.
var acquisitionTestCallback=syscall.NewCallback(func(this,key,timeout uintptr)uintptr{acquisitionTestKey,acquisitionTestTimeout=key,timeout;return acquisitionTestResult})
func TestAcquisitionNativeWrapperReturnAndBoundary(t *testing.T){for _,mode:=range []string{"off","qpc","qpc-native"}{t.Run(mode,func(t *testing.T){acquisitionNativeWrapperTest(t,mode)})}}
func acquisitionNativeWrapperTest(t *testing.T,mode string){
 runtime.LockOSThread();defer runtime.UnlockOSThread()
 dir:=t.TempDir();path:=filepath.Join(dir,"capture.json")
 t.Setenv("MYGO_ACQUIRE_CLOCK",mode);t.Setenv("MYGO_ACQUIRE_OBSERVE","boundary");t.Setenv("MYGO_COMPARE_PURPOSE","preflight");t.Setenv("MYGO_COMPARE_FLAGS","7");t.Setenv("MYGO_READINESS_PATH",filepath.Join(dir,"receipt.json"))
 if err:=naturalobs.Start("phases",path);err!=nil{t.Fatal(err)};defer naturalobs.Stop()
 naturalobs.BindPump();gen:=naturalobs.NaturalOpen();naturalobs.NaturalPrepare(gen,0);naturalobs.NaturalPublished(gen,0,101)
 naturalobs.Media(1,2,0,true,true,false,true,false,true,true,true);naturalobs.Protocol(2,0,true,true,1);naturalobs.NaturalBind(1,2,gen,true)
 naturalobs.DiagnosticLayout(2,true,false,true);naturalobs.Size(2,640,480);naturalobs.Geometry(2,[12]float32{8,138,706,471,47,138,628,471,0,0,706,471});naturalobs.DiagnosticBind(1);naturalobs.DiagnosticRender(1,3,1044,661)
 if !naturalobs.Arm(1,2){t.Fatal("synthetic prepared player did not arm")}
 naturalobs.Media(1,2,1000,true,true,true,true,false,true,true,true)
 acquisitionTestTable[8],acquisitionTestTable[9]=acquisitionTestCallback,acquisitionTestCallback
 acquisitionTestObject.VTable=&acquisitionTestTable;obj:=uintptr(unsafe.Pointer(&acquisitionTestObject));want:=[]uint32{0,0x102,0x80,0x80004005,1}
 for _,op:=range []int{8,9}{for _,hr:=range want {
  acquisitionTestResult=uintptr(hr)
  token:=naturalobs.AcquisitionBegin(1,101,gen,obj,op,0,100,1,3,7)
  var got uintptr;if op==8{got=call(obj,op,0,100)}else{got=call(obj,op,0)};token.End(got)
  if acquisitionTestKey!=0||(op==8&&acquisitionTestTimeout!=100){t.Fatal("native arguments changed")}
  if uint32(got)!=hr{t.Fatalf("wrapper changed raw result: got %#x want %#x",got,hr)}
 }}
 runtime.KeepAlive(acquisitionTestObject);runtime.KeepAlive(acquisitionTestTable)
 if err:=naturalobs.Stop();err!=nil{t.Fatal(err)}
 data,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)}
 var doc struct{Acquisition naturalobs.AcquisitionReport};if json.Unmarshal(data,&doc)!=nil{t.Fatal("invalid encoder")}
 if doc.Acquisition.Total!=int64(2*len(want))||doc.Acquisition.BoundaryMissing!=0{t.Fatal("native boundary not recorded",doc.Acquisition)}
 if mode=="qpc-native" {
  b:=doc.Acquisition.Bridge
  if b.Method!="native-qpc-v1"||!b.Bound||b.Invalid!=0||b.Failures!=0||b.ReadFailures!=0||b.BeginRead.OK||b.EndRead.OK {t.Fatal("wrong native-only bridge")}
  for _,e:=range doc.Acquisition.Rows {if !e.BridgeValid||e.TIDEnter!=b.TID||e.TIDReturn!=b.TID||e.GoEnterOK||e.GoReturnOK||e.GoEnterBeforeQPC!=0||e.GoReturnAfterQPC!=0{t.Fatal("native-only boundary missing or mixed with Go brackets")}}
 }
 for i,e:=range doc.Acquisition.Rows{if (mode=="qpc"&&(!e.BridgeValid||!e.GoEnterOK||!e.GoReturnOK||e.GoEnterBeforeQPC>e.QPCEnter||e.GoReturnAfterQPC<e.QPCReturn||e.QPCEnter<=0||e.QPCReturn<e.QPCEnter||e.TIDEnter!=doc.Acquisition.Bridge.TID||e.TIDReturn!=doc.Acquisition.Bridge.TID))||e.HRESULT!=want[i%len(want)]||e.NativeCalls!=1||e.NativeReturn<e.NativeEnter{t.Fatal("boundary/raw result mismatch",e)}}
}
