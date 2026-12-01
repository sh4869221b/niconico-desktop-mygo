package naturalobs

import (
 "encoding/json"
 "errors"
 "os"
 
)

// Counts and snapshots only: no additional media, renderer, OS or GPU queries.
// The compare recorder's Media predicate is unchanged. An explicitly separate
// preflight purpose observes 0–20 s with the same hooks and never qualifies
// as comparison evidence.
type GateInput struct {
 Host,Source,MediaUS int64
 Target,Confirmed,Playing,Ready,Buffering bool
 Flags int
}
type GateStep struct {
 At int64
 Site string
 Input GateInput
 High,FromStart,RawReady,Preparing,LayoutOK bool
 Rate float64
 VideoW,VideoH,W,H int
 Rect [12]float32
 RendererHost,Chain int64
 Frame int64
 Drawn,Watching bool
}
type Readiness struct {
 Purpose string
 Revision string
 Events []LifecycleEvent
 EventDropped int
 Interruption Interruption
 LastStatus PlaybackStatus
 Version int
 HighStartRequested bool
 Natural NaturalProof
 ExpectedFlags int
 Armed,ArmValid bool
 ArmAttempts,ArmGeneration,ArmAt,ArmHost,ArmSource,ArmChain,ArmMediaUS int64
 ArmRect [12]float32
 ArmReason string
 PlaybackStartedAt,MeasurementAt int64
 QualityReload bool
 AutoSource,HighSource,StartSeekSource int64
 SeekToStartCalls int64
 MediaCalls,TargetCalls,Accepted int64
 CoreMediaCalls,CoreAccepted int64
 CoreReject [8]int64
 LastCore GateStep
 CoreSteps []GateStep
 CoreStepDropped int
 Reject [8]int64 // host,source,target,confirmed,playing,ready,buffering,range (independent)
 HostFrames,MatchedHostFrames,RendererBinds,RenderCalls,DrawCalls,DrawSuccess,WatchingDraws,DrawingCalls int64
 SubmitSites,WatchingSubmits,SubmitCalls,Rows,EligibleRows,StatsGood int64
 GPUTags,GPUAccepted,GPUResults,GPURecorded int64
 FirstTargetAt,LastAt int64
 Last GateStep
 LastRenderer GateStep
 LastTargetRenderer GateStep
 MatchedRendererCalls,UnmatchedRendererCalls int64
 Steps []GateStep
 StepDropped int
 WriteError bool
 Ready bool
 StableSince,StableMedia int64
 BaseRows,BaseStats,BaseGPU int64
}
type readinessState struct {
 Readiness
 path string
 armPath string
 lastAckGeneration int64
 nextWrite int64
 lastState GateStep
 lastCoreState GateStep
 stableKey stableProbeKey
 lastMedia int64
}
type stableProbeKey struct{Host,Source,Chain int64; Flags int; Rect [12]float32}
func configureReadiness(s *session) error {
 purpose:=os.Getenv("MYGO_COMPARE_PURPOSE")
 if purpose=="" {purpose="compare"}
 if purpose!="compare" && purpose!="preflight" {return errors.New("invalid comparison purpose")}
 flags:=7
 switch os.Getenv("MYGO_COMPARE_FLAGS") {case "", "7": case "2":flags=2;default:return errors.New("invalid comparison flags")}
 s.diagnostic.Readiness=Readiness{Version:4,Revision:"v042-v4.2-acq1",Events:make([]LifecycleEvent,0,128),Purpose:purpose,ExpectedFlags:flags,Steps:make([]GateStep,0,128),CoreSteps:make([]GateStep,0,64)}
 s.diagnostic.HighStartRequested=os.Getenv("MYGO_NATURAL_HIGH_START")=="1"
 s.diagnostic.path=os.Getenv("MYGO_READINESS_PATH")
 s.diagnostic.armPath=os.Getenv("MYGO_ARM_PATH")
 if purpose=="preflight" && s.diagnostic.path=="" {return errors.New("preflight receipt path required")}
 return nil
}
func captureRange(us int64) bool {
 if live!=nil {g:=&live.diagnostic;if !g.Armed || !g.ArmValid{return false};if g.Purpose=="preflight" {return us>=0 && us<=20e6}}
 return us>=134e6 && us<=244e6
}
func (g *readinessState) step(site string) {
 g.Last.Site=site
 // State transitions: fixed capacity, no per-frame allocation/logging.
 a,b:=g.Last,g.lastState
 a.At,b.At=0,0;a.Frame,b.Frame=0,0;a.Input.MediaUS,b.Input.MediaUS=0,0
 // Site changes alone must not consume the bound.
 a.Site,b.Site="",""
 if g.Last.Input.MediaUS>=134e6 && g.Last.Input.MediaUS<=244e6 {
  g.LastCore=g.Last
  c:=g.lastCoreState;c.At=0;c.Frame=0;c.Input.MediaUS=0;c.Site=""
  if a!=c {if len(g.CoreSteps)<cap(g.CoreSteps){g.CoreSteps=append(g.CoreSteps,g.Last)}else{g.CoreStepDropped++};g.lastCoreState=g.Last}
 }
 if a!=b {
  if len(g.Steps)<cap(g.Steps) {g.Steps=append(g.Steps,g.Last)} else {g.StepDropped++}
  g.lastState=g.Last
 }
}
func diagnosticMedia(host,source,us int64,target,confirmed,playing,ready,buffer,overlay,panel,follow bool) {
 s:=live;if s==nil{return};g:=&s.diagnostic
 g.MediaCalls++
 flags:=0;if overlay{flags|=1};if panel{flags|=2};if follow{flags|=4}
 in:=GateInput{host,source,us,target,confirmed,playing,ready,buffer,flags}
 g.Last.Input=in;g.Last.At=s.now();g.LastAt=g.Last.At
 oldSource:=g.lastState.Input.Source
 checks:=[8]bool{host>0,source>0,target,confirmed,playing,ready,!buffer,captureRange(us)}
 good:=true
 for i,v:=range checks {if !v {g.Reject[i]++;good=false}}
 if g.Armed && g.ArmGeneration>0 {
  if host!=g.ArmHost || source!=g.ArmSource || flags!=g.ExpectedFlags {g.invalidateArm("source_or_flags_changed")}
  if g.ArmValid && playing && g.PlaybackStartedAt==0 {g.PlaybackStartedAt=g.Last.At;g.ArmReason="recording_after_play"}
 }
 if target {g.TargetCalls++;if g.FirstTargetAt==0{g.FirstTargetAt=g.Last.At}}
 if good {g.Accepted++}
 if us>=134e6 && us<=244e6 {g.CoreMediaCalls++;if good{g.CoreAccepted++};for i,v:=range checks{if !v{g.CoreReject[i]++}}}
 if g.Purpose=="preflight" && (!good || flags!=g.ExpectedFlags || (oldSource>0 && oldSource!=source)) {g.StableSince,g.StableMedia=0,0;g.Ready=false}
 naturalMedia(in)
 g.step("media")
}
func diagnosticProtocol(source int64,high bool,rate float64) {
 if live==nil{return};g:=&live.diagnostic
 if source!=g.Last.Input.Source{return}
 if g.Last.Input.Target && source>0 {if !high && g.AutoSource==0 {g.AutoSource=source};if high {g.HighSource=source;g.QualityReload=g.AutoSource>0 && source!=g.AutoSource}}
 if g.Purpose=="preflight" && (!high || rate!=1) {g.StableSince,g.StableMedia=0,0;g.Ready=false}
 if g.Armed && g.ArmGeneration>0 && (source!=g.ArmSource || !high || rate!=1){g.invalidateArm("quality_source_or_rate_changed")}
 g.Last.High,g.Last.Rate=high,rate;g.Last.FromStart=live.comparison.FromStart
 g.step("protocol")
}
func DiagnosticLayout(source int64,ready,preparing,layout bool) {
 if live==nil{return};g:=&live.diagnostic
 if g.Armed && g.ArmGeneration>0 && source==g.ArmSource && !layout {g.invalidateArm("layout_changed")}
 if source==g.Last.Input.Source {g.Last.RawReady,g.Last.Preparing,g.Last.LayoutOK=ready,preparing,layout;g.step("layout")}
}
func DiagnosticSeek(source,us int64){NaturalAppSeek(source);if live!=nil{live.diagnostic.invalidateArm("seek_request")}}
func diagnosticSize(source int64,w,h int) {
 if live==nil{return};g:=&live.diagnostic
 if g.Armed && g.ArmGeneration>0 && source==g.ArmSource && (w!=640 || h!=480) {g.invalidateArm("video_size_changed")}
 if source==g.Last.Input.Source {g.Last.VideoW,g.Last.VideoH=w,h;g.step("size")}
}
func diagnosticGeometry(source int64,r [12]float32) {
 if live==nil{return};g:=&live.diagnostic
 if g.Armed && g.ArmGeneration>0 && source==g.ArmSource && r!=g.ArmRect {g.invalidateArm("geometry_changed")}
 if source==g.Last.Input.Source {g.Last.Rect=r;g.step("geometry")}
}
func diagnosticHost(host int64){
 if live==nil{return};g:=&live.diagnostic;g.HostFrames++
 if host>0 && host==g.Last.Input.Host {g.MatchedHostFrames++}
}
func DiagnosticBind(host int64){
 if live==nil{return};g:=&live.diagnostic;g.RendererBinds++
 g.Last.RendererHost=host;g.step("bind")
}
func DiagnosticRender(host,chain int64,w,h int){
 if live==nil{return};g:=&live.diagnostic;g.RenderCalls++
 if g.Armed && g.ArmGeneration>0 && host==g.ArmHost && chain!=g.ArmChain {g.invalidateArm("renderer_chain_changed")}
 g.Last.RendererHost,g.Last.Chain,g.Last.W,g.Last.H=host,chain,w,h
 g.Last.Watching=Watching(host);g.LastRenderer=g.Last
 if host>0 && host==g.Last.Input.Host {g.MatchedRendererCalls++;g.LastTargetRenderer=g.Last}else{g.UnmatchedRendererCalls++};g.step("render")
}
func DiagnosticDraw(host,chain,frame int64,w,h int,drawn bool){
 if live==nil{return};g:=&live.diagnostic;g.DrawCalls++
 if drawn {g.DrawSuccess++};if drawn && Watching(host){g.WatchingDraws++}
 g.Last.RendererHost,g.Last.Chain,g.Last.Frame,g.Last.W,g.Last.H,g.Last.Drawn=host,chain,frame,w,h,drawn
 g.Last.Watching=Watching(host);g.LastRenderer=g.Last
 if host>0 && host==g.Last.Input.Host {g.LastTargetRenderer=g.Last}
 g.step("draw")
}
func DiagnosticSubmitSite(host int64){if live!=nil{live.diagnostic.SubmitSites++;if Watching(host){live.diagnostic.WatchingSubmits++}}}
func readinessEligible(s *session,row Sample) bool {
 g:=&s.diagnostic;v:=g.Last;m:=v.Input;c:=row.Draw.Comparison
 return g.Armed && g.ArmValid && g.ArmGeneration>0 && c.ArmGeneration==g.ArmGeneration && row.Host==g.ArmHost && row.Draw.Source==g.ArmSource && row.Chain==g.ArmChain && c.Rect==g.ArmRect && row.At>=g.ArmAt && row.Eligible && row.PumpThread && row.Stats.IDHR==0 && row.Stats.StatsHR==0 && row.Stats.Hz>0 && row.Stats.Shown>0 &&
 m.Target && m.Confirmed && m.Playing && m.Ready && !m.Buffering && v.RawReady && !v.Preparing &&
 g.Natural.Verified && g.Natural.Invalid=="" && c.NaturalGeneration==g.Natural.Generation && c.NaturalVerified && v.LayoutOK && v.High && c.High && c.FromStart && c.Rate==1 && v.Rate==1 &&
 m.Flags==g.ExpectedFlags && row.Draw.Flags==g.ExpectedFlags && row.Draw.VideoW==640 && row.Draw.VideoH==480 &&
 row.Draw.W==1044 && row.Draw.H==661 && m.Host==row.Host && m.Source==row.Draw.Source &&
 c.Source==m.Source && row.Draw.ClockAt<=c.GeometryAt && c.GeometryAt<=row.Draw.At && c.Rect==v.Rect &&
 c.Rect[2]>0 && c.Rect[3]>0 && c.Rect[6]>0 && c.Rect[7]>0 && c.Rect[10]>0 && c.Rect[11]>0
}
func diagnosticRow(row Sample){
 s:=live;if s==nil{return};g:=&s.diagnostic
 g.Rows++;if row.Eligible {g.EligibleRows++}
 if row.Stats.IDHR==0 && row.Stats.StatsHR==0 && row.Stats.Hz>0 && row.Stats.Shown>0 {g.StatsGood++}
 if g.Purpose!="preflight" {return}
 now:=s.now()
 if !readinessEligible(s,row) {g.StableSince,g.StableMedia=0,0;g.Ready=false;return}
 if g.MeasurementAt==0 {g.MeasurementAt=now}
 key:=stableProbeKey{row.Host,row.Draw.Source,row.Chain,row.Draw.Flags,cRect(row)}
 if key!=g.stableKey || row.Draw.MediaUS<g.lastMedia || row.Draw.MediaUS-g.lastMedia>2e6 {g.StableSince,g.StableMedia=0,0;g.Ready=false}
 g.stableKey,g.lastMedia=key,row.Draw.MediaUS
 // A change of source/host/chain/rect invalidates stability even when all
 // individual conditions are true. Compare with the preceding accepted draw.
 if g.StableSince==0 {g.StableSince,g.StableMedia=now,row.Draw.MediaUS;g.BaseRows,g.BaseStats,g.BaseGPU=g.Rows,g.StatsGood,g.GPURecorded}
 if now-g.StableSince>=3e9 && row.Draw.MediaUS-g.StableMedia>=3e6 && g.Rows-g.BaseRows>=30 && g.StatsGood-g.BaseStats>=30 && g.GPURecorded-g.BaseGPU>0 {g.Ready=true}
}
func (g *readinessState) heartbeat(s *session,force bool) {
 if g.Purpose!="preflight" || g.path=="" {return}
 now:=s.now();if !force && now<g.nextWrite{return};g.nextWrite=now+1e9
 // Only the explicit short preflight writes live receipts; compare keeps
 // counters in RAM and encodes them at normal exit.
 g.LastAt=now
 data,err:=json.Marshal(g.Readiness)
 if err==nil {tmp:=g.path+".tmp";err=os.WriteFile(tmp,data,0600);if err==nil{err=os.Rename(tmp,g.path)}}
 if err!=nil{g.WriteError=true}
}
func DiagnosticHeartbeat(){if live!=nil{live.diagnostic.heartbeat(live,false)}}
func cRect(row Sample)[12]float32{return row.Draw.Comparison.Rect}

// Acknowledgements for full trials are written only during preparation, before
// the first post-arm playing observation. The launcher stops polling after ACK.
func (g *readinessState) armReceipt(){
 if g.Purpose!="compare" || g.armPath=="" {return}
 if g.PlaybackStartedAt!=0 && (g.ArmGeneration<=g.lastAckGeneration || g.ArmMediaUS>2e6 || g.Last.Input.MediaUS>2e6){return}
 data,err:=json.Marshal(g.Readiness)
 if err==nil{tmp:=g.armPath+".tmp";err=os.WriteFile(tmp,data,0600);if err==nil{err=os.Rename(tmp,g.armPath)}}
 if err!=nil{g.WriteError=true}else if g.Armed&&g.ArmValid{g.lastAckGeneration=g.ArmGeneration}
}
