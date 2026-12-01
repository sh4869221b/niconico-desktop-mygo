package naturalobs

// All hooks run on the original UI thread. Fixed bounds; no pixels/URLs stored.
type NaturalProof struct {
 Generation,Host,Source,OpenedAt,BoundAt int64
 High,Closed,Candidate,Verified,Anchor bool
 LastInput GateInput
 PrepareCalls,PrepareTargetUS,AppSeeks,SeekRequests,APISeeks,ImplicitSeeks int64
 Publications,FirstPTS,LastPTS,FirstMediaUS,LastMediaUS,ConfirmedSamples int64
 Presented,FirstPresentedPTS,LastPresentedPTS,LastShown int64
 Reads,Queries int64
 Invalid string
 Evidence []NaturalEndpoint
 slots [3]naturalSurface
}
type NaturalEndpoint struct{Host,Chain,Frame,Generation,PTS,Serial int64;Surface uint64;SubmissionID,ShownID,ObservedID uint32;QPC,Hz int64}
type naturalSurface struct{ID uint64;PTS,Serial int64}
type naturalFrame struct{Host,Chain,Frame,Generation,PTS,Serial int64;Surface uint64;Ambiguous bool;ID uint32}
type naturalState struct {
 Count int64
 Engines [32]NaturalProof
 Current int64
 Reads [256]naturalFrame
 Presents [256]naturalFrame
}
func NaturalHighStart()bool{return live!=nil && live.diagnostic.HighStartRequested}
func NaturalOpen()int64{
 if live==nil{return 0};n:=&live.natural;n.Count++
 if n.Count>int64(len(n.Engines)){live.diagnostic.Natural.Invalid="engine_capacity";return 0}
 p:=&n.Engines[n.Count-1];*p=NaturalProof{Generation:n.Count,OpenedAt:live.now(),FirstPTS:-1,LastPTS:-1,FirstPresentedPTS:-1,LastPresentedPTS:-1,FirstMediaUS:-1,LastMediaUS:-1,Evidence:make([]NaturalEndpoint,0,8)}
 return n.Count
}
func naturalProof(gen int64)*NaturalProof{if live==nil||gen<=0||gen>live.natural.Count||gen>32{return nil};return &live.natural.Engines[gen-1]}
func naturalSync(p *NaturalProof){
 if live==nil||p==nil||p.Generation!=live.natural.Current{return}
 live.diagnostic.Natural=*p
 if live.comparison.Source==p.Source {
  live.comparison.NaturalGeneration=p.Generation;live.comparison.NaturalVerified=p.Verified && p.Invalid==""
 }
 if p.Invalid!=""{live.diagnostic.invalidateArm("natural_start_"+p.Invalid)}
}
func naturalBad(p *NaturalProof,why string){if p!=nil {if p.Invalid==""{p.Invalid=why};p.Verified=false;p.Candidate=false;naturalSync(p)}}
func NaturalPrepare(gen,target int64){if p:=naturalProof(gen);p!=nil{p.PrepareCalls++;p.PrepareTargetUS=target;if target!=0{naturalBad(p,"nonzero_initial_target")};naturalSync(p)}}
func NaturalSeek(gen int64,kind int){
 p:=naturalProof(gen);if p==nil{return}
 switch kind{case 0:p.AppSeeks++;case 1:p.SeekRequests++;case 2:p.APISeeks++;case 3:p.ImplicitSeeks++}
 naturalBad(p,"seek_observed")
}
func NaturalAppSeek(source int64){if live!=nil {for i:=int64(0);i<live.natural.Count&&i<32;i++{p:=&live.natural.Engines[i];if p.Source==source{NaturalSeek(p.Generation,0)}}}}
func NaturalBind(host,source,gen int64,high bool){
 p:=naturalProof(gen);if p==nil||host<=0||source<=0{return}
 m:=live.diagnostic.Last.Input;if m.Host>0 && (m.Host!=host||m.Source!=source){naturalBad(p,"stale_ui_source");return}
 if p.Closed{naturalBad(p,"closed_binding");return}
 if p.Source!=0 && (p.Source!=source||p.Host!=host||p.High!=high){naturalBad(p,"stale_binding");return}
 if live.natural.Current!=0 && live.natural.Current!=gen && live.diagnostic.Armed {live.diagnostic.invalidateArm("source_generation_changed")}
 if p.Source==0 {p.Host,p.Source,p.High,p.BoundAt=host,source,high,live.now()}
 live.natural.Current=gen;naturalSync(p);naturalMedia(live.diagnostic.Last.Input)
}
func NaturalPublished(gen,pts int64,surface uint64){
 p:=naturalProof(gen);if p==nil{return}
 if surface==0||pts<0{naturalBad(p,"no_native_publication");return}
 if p.Publications==0 {p.FirstPTS=pts;if pts>2e7{naturalBad(p,"first_pts_not_near_zero")}}
 if p.Publications>0 && pts<p.LastPTS{naturalBad(p,"pts_regression")}
 p.Publications++;p.LastPTS=pts
 slot:=-1
 for i:=range p.slots{if p.slots[i].ID==surface{slot=i;break};if p.slots[i].ID==0&&slot<0{slot=i}}
 if slot<0{naturalBad(p,"surface_capacity");return}
 p.slots[slot]=naturalSurface{surface,pts,p.Publications}
 p.Candidate=p.Invalid=="" && p.FirstPTS>=0 && p.FirstPTS<=2e7 && p.Publications>0
 naturalSync(p)
}
func naturalMedia(m GateInput){
 if live==nil{return};p:=naturalProof(live.natural.Current)
 if p==nil||p.Source!=m.Source||p.Host!=m.Host||!p.High||!m.Target{return}
 if p.Anchor && m.Playing && (!m.Confirmed||!m.Ready||m.Buffering){recordInterruption(p,m);naturalBad(p,"playback_interrupted")}
 observePlaybackTransition(p,m)
 if m.Confirmed && m.Ready && !m.Buffering {
  if !p.Anchor {p.Anchor=true;p.FirstMediaUS=m.MediaUS;if m.MediaUS<0||m.MediaUS>2e6{naturalBad(p,"first_clock_not_near_zero")}}
  if p.LastMediaUS>=0 && (m.MediaUS<p.LastMediaUS||m.MediaUS-p.LastMediaUS>2e6){naturalBad(p,"clock_discontinuity")}
  if m.MediaUS!=p.LastMediaUS{p.ConfirmedSamples++};p.LastMediaUS=m.MediaUS
 }
 naturalSync(p)
}
func NaturalRead(host,chain,frame int64,surface uint64){
 if live==nil{return};p:=naturalProof(live.natural.Current)
 if p==nil||!p.High||p.Host!=host||p.Invalid!=""||p.Verified||p.LastMediaUS>2e6{return}
 for _,v:=range p.slots{if v.ID==surface && v.ID!=0{
  p.Reads++;idx:=frame%256;old:=live.natural.Reads[idx]
  x:=naturalFrame{Host:host,Chain:chain,Frame:frame,Generation:p.Generation,PTS:v.PTS,Serial:v.Serial,Surface:surface}
  if old.Frame==frame&&old.Host==host&&old.Chain==chain&&(old.Generation!=x.Generation||old.Serial!=x.Serial){x.Ambiguous=true}
  live.natural.Reads[idx]=x;naturalSync(p);return
 }}
}
func NaturalPresent(host,chain,frame int64,eligible bool,read func()Stats){
 if live==nil||!eligible||Watching(host)||!live.diagnostic.Last.Input.Playing{return};p:=naturalProof(live.natural.Current)
 if p==nil||p.Host!=host||!p.High||p.Verified||p.Invalid!=""||p.LastMediaUS<0||p.LastMediaUS>2e6{return}
 if p.Queries>=240{naturalBad(p,"early_query_budget");return}
 p.Queries++;NaturalStats(host,chain,frame,read())
}
func NaturalStats(host,chain,frame int64,s Stats){
 if live==nil{return};p:=naturalProof(live.natural.Current)
 if p==nil||p.Verified||p.Invalid!=""||p.Host!=host{return}
 x:=live.natural.Reads[frame%256]
 if x.Host!=host||x.Chain!=chain||x.Frame!=frame||x.Generation!=p.Generation||x.Ambiguous{return}
 x.ID=s.ID;live.natural.Presents[int(s.ID)%256]=x
 if s.IDHR!=0||s.StatsHR!=0||s.Hz<=0||s.QPC<=0||s.SyncRefresh!=s.Refresh||s.Shown==0{return}
 shown:=live.natural.Presents[int(s.Shown)%256]
 if shown.ID!=s.Shown||shown.Host!=host||shown.Chain!=chain||shown.Generation!=p.Generation||shown.Ambiguous{return}
 if int64(s.Shown)<=p.LastShown{return};p.LastShown=int64(s.Shown)
 if p.Presented==0 {p.FirstPresentedPTS=shown.PTS;if shown.PTS<0||shown.PTS>2e7{naturalBad(p,"first_present_not_near_zero");return}}
 if p.Presented>0 && shown.PTS<p.LastPresentedPTS{naturalBad(p,"present_pts_regression");return}
 if p.Presented==0||shown.PTS>p.LastPresentedPTS{p.Presented++;if len(p.Evidence)<cap(p.Evidence){p.Evidence=append(p.Evidence,NaturalEndpoint{shown.Host,shown.Chain,shown.Frame,shown.Generation,shown.PTS,shown.Serial,shown.Surface,shown.ID,s.Shown,s.ID,s.QPC,s.Hz})}};p.LastPresentedPTS=shown.PTS
 p.Verified=p.Candidate&&p.Anchor&&p.High&&p.Publications>=2&&p.LastPTS>p.FirstPTS&&p.Presented>=2&&p.LastPresentedPTS>p.FirstPresentedPTS&&p.ConfirmedSamples>=2&&p.LastMediaUS>p.FirstMediaUS
 naturalSync(p)
}
func NaturalCanArm(source int64,playing bool)bool{
 if live==nil{return false};p:=naturalProof(live.natural.Current)
 return p!=nil&&p.Source==source&&p.High&&!p.Closed&&p.Invalid==""&&p.Candidate&&p.Anchor&&p.LastMediaUS>=0&&p.LastMediaUS<=2e6&&(!playing||p.Verified)
}

func NaturalClosed(gen int64){if p:=naturalProof(gen);p!=nil{p.Closed=true;naturalSync(p)}}
