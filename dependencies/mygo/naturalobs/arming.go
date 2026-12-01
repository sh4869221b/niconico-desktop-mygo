package naturalobs

// Arming never plays, pauses or seeks. The caller supplies the current native
// player identity; only a paused, completely prepared player can be armed.
func Arm(host,source int64) bool {
 s:=live;if s==nil{return false};g:=&s.diagnostic;g.ArmAttempts++;defer g.armReceipt()
 if g.Armed && g.ArmValid {g.ArmReason="already_armed";return false}
 v:=g.Last;m:=v.Input;r:=g.LastTargetRenderer
 reason:=""
 switch {
 case host<=0 || source<=0 || host!=m.Host || source!=m.Source:reason="current_player_identity"
 case !m.Target:reason="target"
 case m.Playing && !g.Natural.Verified:reason="early_progression_not_yet_verified"
 case !m.Confirmed || !m.Ready || !v.RawReady || v.Preparing || m.Buffering:reason="confirmed_ready_without_buffering"
 case !v.High:reason="high_source"
 case !NaturalCanArm(source,m.Playing) || !v.FromStart || m.MediaUS<0 || m.MediaUS>2e6:reason="natural_zero_seek_start_not_verified"
 case m.Flags!=g.ExpectedFlags || !v.LayoutOK || v.Rate!=1:reason="flags_layout_rate"
 case v.VideoW!=640 || v.VideoH!=480 || r.W!=1044 || r.H!=661:reason="video_client_size"
 case r.RendererHost!=host || r.Chain<=0:reason="renderer_association"
 case v.Rect[2]<=0 || v.Rect[3]<=0 || v.Rect[6]<=0 || v.Rect[7]<=0 || v.Rect[10]<=0 || v.Rect[11]<=0:reason="geometry"
 }
 if reason!="" {g.ArmReason=reason;return false}
 g.Armed,g.ArmValid=true,true;g.ArmGeneration++;g.ArmAt=s.now()
 g.ArmHost,g.ArmSource,g.ArmChain,g.ArmMediaUS=host,source,r.Chain,m.MediaUS
 g.ArmRect=v.Rect;g.ArmReason="armed_waiting_for_play"
 g.PlaybackStartedAt,g.MeasurementAt,g.StableSince,g.StableMedia=0,0,0,0;if m.Playing{g.PlaybackStartedAt=g.ArmAt};g.Ready=false
 s.comparison.ArmGeneration=g.ArmGeneration
 // First post-arm Media starts a fresh recorder epoch. Preparation time/rows
 // cannot be mistaken for measurement exposure.
 s.active=false
 g.nextWrite=0;g.heartbeat(s,true)
 return true
}
func (g *readinessState) invalidateArm(reason string){
 if !g.Armed || g.ArmGeneration==0{return}
 g.ArmValid=false;g.ArmReason=reason;g.Ready=false;g.StableSince,g.StableMedia=0,0
}
func ArmStatus()(bool,bool,int64){if live==nil{return false,false,0};g:=live.diagnostic;return g.Armed,g.ArmValid,g.ArmGeneration}
