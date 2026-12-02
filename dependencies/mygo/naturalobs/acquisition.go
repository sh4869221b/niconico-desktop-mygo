package naturalobs

import ("os";"errors")
 var errAcquisitionMode=errors.New("invalid acquisition observation mode")

const acquisitionCapacity = 32768
const acquisitionSurfaceCapacity = 96
const AcqWriter = 1
const AcqReader = 2
const AcqAcquire = 8
const AcqRelease = 9

type AcquisitionEvent struct {
 GoEnterBeforeQPC int64 `json:",string"`
 GoReturnAfterQPC int64 `json:",string"`
 GoEnterOK,GoReturnOK bool
 QPCEnter int64 `json:",string"`
 QPCReturn int64 `json:",string"`
 TIDEnter,TIDReturn uint32
 QPCEnterOK,QPCReturnOK,BridgeValid bool
 Seq,Host,Chain,Frame,Source,Generation,RequestedGeneration,ArmGeneration,MediaUS int64
 Surface uint64
 Role,Operation int
 Key uint64
 TimeoutMS uint32
 OuterEnter,NativeEnter,NativeReturn,OuterExit int64
 NativeCalls int
 HRESULT uint32
 Class string
 MatchedSurface,Nested,LedgerKnown,LedgerConflict bool
 PriorOwnerRole int
 PriorAcquireSeq,PriorAcquiredAt,PriorReleaseSeq,PriorReleasedAt int64
}
type AcquisitionReport struct {
 Bridge BridgeReport
 Mode string
 Capacity,SurfaceCapacity int
 Started,Total,Dropped,SurfaceMisses,PointerRebindings,PendingConflicts,BoundaryMissing int64
 // writer/reader, acquire/release, S_OK/timeout/abandoned/failure/other
 Counts [2][2][5]int64
 Rows []AcquisitionEvent
}
type acquisitionSurface struct {
 ID uint64
 Generation int64
 Writer,Reader uintptr // private only: NEVER encoded
 OwnerRole int
 AcquireSeq,AcquiredAt,ReleaseSeq,ReleasedAt int64
 Known bool
}
type acquisitionPending struct {Event AcquisitionEvent; Obj uintptr; Slot int; Record bool}
type acquisitionState struct {
 Report AcquisitionReport
 Surfaces [acquisitionSurfaceCapacity]acquisitionSurface
 Depth int
 Stack [8]acquisitionPending
 Seq int64
}
type AcquisitionToken struct {Seq int64;Depth int}
func configureAcquisition(s *session) error {
 mode:=os.Getenv("MYGO_ACQUIRE_OBSERVE")
 if mode==""||mode=="off" {return bridgeConfigure(s)}
 if mode!="boundary" {return errAcquisitionMode}
 s.acquisition=&acquisitionState{Report:AcquisitionReport{Mode:mode,Capacity:acquisitionCapacity,SurfaceCapacity:acquisitionSurfaceCapacity,Rows:make([]AcquisitionEvent,0,acquisitionCapacity)}}
 return bridgeConfigure(s)
}
func acquisitionClass(hr uint32)(string,int){
 switch {case hr==0:return "S_OK",0;case hr==0x102:return "WAIT_TIMEOUT",1;case hr==0x80:return "WAIT_ABANDONED",2;case int32(hr)<0:return "HRESULT_FAILURE",3;default:return "OTHER_NONZERO",4}
}
func AcquisitionSequence()int64{if live==nil||live.acquisition==nil{return 0};return live.acquisition.Seq}
func acquisitionSnapshot(s *session)AcquisitionReport{if s.acquisition==nil{return AcquisitionReport{Mode:"off"}};bridgeFinish(s);return s.acquisition.Report}
func (a *acquisitionState) surface(role int,id uint64,gen int64,obj uintptr)(int,bool){
 slot:=-1
 for i:=range a.Surfaces {
  p:=&a.Surfaces[i]
  if id>0&&p.ID==id {slot=i;break}
  if id==0&&obj!=0&&((role==AcqWriter&&p.Writer==obj)||(role==AcqReader&&p.Reader==obj)){slot=i;break}
 }
 if slot<0&&role==AcqWriter&&id>0&&gen>0 {
  for i:=range a.Surfaces{if a.Surfaces[i].ID==0{a.Surfaces[i]=acquisitionSurface{ID:id,Generation:gen,Known:true};slot=i;break}}
 }
 if slot<0{a.Report.SurfaceMisses++;return -1,false}
 p:=&a.Surfaces[slot]
 if (gen>0&&p.Generation!=gen)||obj==0 {p.Known=false;return slot,false}
 prior:=&p.Writer;if role==AcqReader{prior=&p.Reader}
 // Native pointers may be recycled after a texture/cache entry is freed.
 // Retire prior bindings by anonymous resource identity before resolving a release.
 for i:=range a.Surfaces{if i!=slot{old:=&a.Surfaces[i];binding:=&old.Writer;if role==AcqReader{binding=&old.Reader};if *binding==obj{*binding=0;old.Known=false;a.Report.PointerRebindings++}}}
 rebound:=*prior!=0&&*prior!=obj
 if rebound{p.Known=false;a.Report.PointerRebindings++};*prior=obj
 return slot,!rebound
}
// UI thread only. Begin precedes the original wrapper; it neither acquires nor releases.
func AcquisitionBegin(role int,surface uint64,gen int64,obj uintptr,operation int,key uint64,timeout uint32,host,chain,frame int64)AcquisitionToken{
 s:=live;if s==nil||s.acquisition==nil{return AcquisitionToken{}};a:=s.acquisition
 record:=s.active&&captureRange(s.media);if record{a.Report.Started++}
 a.Seq++;a.Depth++;t:=AcquisitionToken{a.Seq,a.Depth}
 if a.Depth>len(a.Stack){a.Report.PendingConflicts++;return t}
 slot,matched:=a.surface(role,surface,gen,obj)
 e:=AcquisitionEvent{Seq:a.Seq,Role:role,Operation:operation,Surface:surface,Generation:gen,RequestedGeneration:gen,Host:host,Chain:chain,Frame:frame,Key:key,TimeoutMS:timeout,OuterEnter:s.now(),MatchedSurface:matched,Nested:a.Depth>1,ArmGeneration:s.diagnostic.ArmGeneration,MediaUS:s.diagnostic.Last.Input.MediaUS}
 if e.Nested{a.Report.PendingConflicts++}
 if slot>=0 {
  p:=&a.Surfaces[slot];e.Surface,e.Generation=p.ID,p.Generation
  e.LedgerKnown=p.Known;e.PriorOwnerRole=p.OwnerRole;e.PriorAcquireSeq,e.PriorAcquiredAt=p.AcquireSeq,p.AcquiredAt;e.PriorReleaseSeq,e.PriorReleasedAt=p.ReleaseSeq,p.ReleasedAt
  if n:=naturalProof(p.Generation);n!=nil{e.Source=n.Source}
  if e.Host==0{e.Host=s.currentHost}
 }
 // The selected recorder epoch and padded capture window are unchanged.
 a.Stack[a.Depth-1]=acquisitionPending{e,obj,slot,record}
 return t
}
// Called only after vtable lookup and argument preparation, immediately before SyscallN.
// No claim that this timestamp is a kernel-entry or scheduler event.
func AcquisitionNativePending(obj uintptr,operation int)bool{
 if live==nil||live.acquisition==nil{return false};a:=live.acquisition
 if a.Depth<=0||a.Depth>len(a.Stack){return false};p:=&a.Stack[a.Depth-1]
 return p.Record&&p.Obj==obj&&p.Event.Operation==operation&&p.Event.NativeCalls==0
}
func AcquisitionNativeEnter(){
 s:=live;if s==nil||s.acquisition==nil{return};a:=s.acquisition
 if a.Depth<=0||a.Depth>len(a.Stack){return};e:=&a.Stack[a.Depth-1].Event;if a.Report.Bridge.Mode=="qpc"{bridgeBeforeGo(e)};e.NativeEnter=s.now();e.NativeCalls++;if usesNativeQPC(a.Report.Bridge.Mode){bridgeEnter(s,e)}
}
func AcquisitionNativeReturn(){
 s:=live;if s==nil||s.acquisition==nil{return};a:=s.acquisition
 if a.Depth>0&&a.Depth<=len(a.Stack){e:=&a.Stack[a.Depth-1].Event;if usesNativeQPC(a.Report.Bridge.Mode){bridgeReturn(s,e)};e.NativeReturn=s.now();if a.Report.Bridge.Mode=="qpc"{bridgeAfterGo(e)}}
}
func(t AcquisitionToken) End(raw uintptr){
 s:=live;if t.Seq==0||s==nil||s.acquisition==nil{return};a:=s.acquisition
 if t.Depth!=a.Depth{a.Report.PendingConflicts++;return}
 if a.Depth>len(a.Stack){a.Depth--;return}
 p:=a.Stack[a.Depth-1];a.Depth--;e:=p.Event
 if e.Seq!=t.Seq{a.Report.PendingConflicts++;return}
 e.OuterExit=s.now();e.HRESULT=uint32(raw);class,index:=acquisitionClass(e.HRESULT);e.Class=class
 if p.Slot>=0 {
  v:=&a.Surfaces[p.Slot]
  if !e.MatchedSurface||e.Nested{v.Known=false}
  if e.Operation==AcqAcquire {
   if e.HRESULT==0 {
    if v.OwnerRole!=0{e.LedgerConflict=true;v.Known=false}
    v.OwnerRole,v.AcquireSeq,v.AcquiredAt=e.Role,e.Seq,e.OuterExit
   }else if e.HRESULT!=0x102{v.Known=false}
  }else{
   if e.HRESULT==0&&v.OwnerRole==e.Role {v.OwnerRole=0;v.ReleaseSeq,v.ReleasedAt=e.Seq,e.OuterExit}else{e.LedgerConflict=true;v.Known=false}
  }
 }
 if p.Record {
  if usesNativeQPC(a.Report.Bridge.Mode){bridgeCheck(&a.Report.Bridge,&e)}
 jointAcquisition(s,e)
  a.Report.Total++
  r,o:=e.Role-1,0;if e.Operation==AcqRelease{o=1};if r>=0&&r<2{a.Report.Counts[r][o][index]++}
  if e.NativeCalls!=1||e.NativeEnter<e.OuterEnter||e.NativeReturn<e.NativeEnter||e.OuterExit<e.NativeReturn{a.Report.BoundaryMissing++}
  if len(a.Report.Rows)<cap(a.Report.Rows){a.Report.Rows=append(a.Report.Rows,e)}else{a.Report.Dropped++}
 }
}
