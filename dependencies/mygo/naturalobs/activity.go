package naturalobs

// Single UI-thread state. No text, URL, credential or pixel data is retained.
type Activity struct {
 Source int64
 PanelCalls,FollowEvaluations,HighlightEvaluations,HighlightChanges,HighlightedRows,MarkerRows int64
 AutoScrollRequests,AnchorRestores,ManualScrollInputs,SelectionInputs int64
 OverlayCalls,OverlayLabels,ViewportSamples,ViewportChanges int64
 FirstVisible,LastVisible int
 LastGroup int64
 Manual bool
}
func ActivityEvent(source int64,kind string,value int64){
 if live==nil||source<=0{return};a:=&live.activity
 if a.Source!=source{*a=Activity{Source:source,LastGroup:-1,FirstVisible:-1,LastVisible:-1}}
 switch kind{
 case "panel":a.PanelCalls++
 case "follow":a.FollowEvaluations++
 case "highlight":a.HighlightEvaluations++;if a.LastGroup!=value{a.HighlightChanges++};a.LastGroup=value
 case "color":a.HighlightedRows++
 case "marker":a.MarkerRows++
 case "auto_scroll":a.AutoScrollRequests++
 case "anchor_restore":a.AnchorRestores++
 case "manual_scroll":a.ManualScrollInputs++
 case "selection_input":a.SelectionInputs++
 case "overlay":a.OverlayCalls++
 case "labels":a.OverlayLabels+=value
 }
}
func ActivityViewport(source int64,first,last int,manual bool){
 if live==nil||live.activity.Source!=source{return};a:=&live.activity
 if a.ViewportSamples>0&&(a.FirstVisible!=first||a.LastVisible!=last){a.ViewportChanges++}
 a.FirstVisible,a.LastVisible,a.Manual=first,last,manual;a.ViewportSamples++
}
func ActivitySnapshot()Activity{if live==nil{return Activity{}};return live.activity}

type PlaybackStatus struct{At,Source int64; Paused,Ended,Error bool}
type LifecycleEvent struct{At,Source,Generation int64;Kind string;Input GateInput;Status PlaybackStatus}
type Interruption struct {
 At,Generation int64
 Before,After GateInput
 Status PlaybackStatus
 PrecedingEvent LifecycleEvent
 Classification string
}
func Lifecycle(source int64,kind string){
 if live==nil{return};g:=&live.diagnostic
 e:=LifecycleEvent{At:live.now(),Source:source,Generation:live.natural.Current,Kind:kind,Input:g.Last.Input,Status:g.LastStatus}
 if len(g.Events)<cap(g.Events){g.Events=append(g.Events,e)}else{g.EventDropped++}
}
func DiagnosticStatus(source int64,paused,ended,failed bool){
 if live==nil{return};g:=&live.diagnostic
 old:=g.LastStatus;g.LastStatus=PlaybackStatus{live.now(),source,paused,ended,failed}
 if old.Source!=source||old.Paused!=paused||old.Ended!=ended||old.Error!=failed{Lifecycle(source,"status_transition")}
}
func observePlaybackTransition(p *NaturalProof,m GateInput){
 old:=p.LastInput
 if old.Source!=m.Source||old.Confirmed!=m.Confirmed||old.Playing!=m.Playing||old.Ready!=m.Ready||old.Buffering!=m.Buffering{Lifecycle(m.Source,"media_transition")}
 p.LastInput=m
}
func recordInterruption(p *NaturalProof,m GateInput){
 g:=&live.diagnostic;if g.Interruption.At!=0&&g.Interruption.Generation==p.Generation{return}
 x:=Interruption{At:live.now(),Generation:p.Generation,Before:p.LastInput,After:m,Status:g.LastStatus,Classification:"unattributed_state_loss"}
 // A close callback is evidence of a close request, not of which actor made it.
 // Only a same-source event within 2 seconds is used as context; never changes acceptance.
 for i:=len(g.Events)-1;i>=0;i--{e:=g.Events[i];if x.At-e.At>2e9{break};if e.Generation!=p.Generation||(e.Source!=m.Source&&e.Source!=0){continue}
  switch e.Kind {
  case "player_close_request","main_close_request","quit_request","session_end_request":x.Classification="close_request_preceded_state_loss"
  case "decoder_error","startup_timeout","fail_stream":x.Classification="app_failure_preceded_state_loss"
  case "playback_toggle":x.Classification="playback_control_preceded_state_loss"
  case "source_stop","engine_close":x.Classification="source_teardown_preceded_state_loss"
  default:continue
  };x.PrecedingEvent=e;if e.Kind!="source_stop"&&e.Kind!="engine_close"{break}
 }
 if x.Classification=="unattributed_state_loss"&&m.Buffering{x.Classification="buffering_without_observed_control"}
 g.Interruption=x;Lifecycle(m.Source,"playback_interrupted")
}

func NaturalClosing(gen int64){if p:=naturalProof(gen);p!=nil{Lifecycle(p.Source,"engine_close");g:=&live.diagnostic;if len(g.Events)>0{g.Events[len(g.Events)-1].Generation=gen}}}
