package naturalobs
import "testing"
func TestInterruptionKeepsTriggerAndStateWithoutRelaxingGate(t *testing.T){
 for _,tc:=range []struct{event,want string}{{"","buffering_without_observed_control"},{"player_close_request","close_request_preceded_state_loss"},{"decoder_error","app_failure_preceded_state_loss"},{"playback_toggle","playback_control_preceded_state_loss"}}{t.Run(tc.want,func(t *testing.T){
  beginGateTest(t,"preflight");gen:=naturalCandidate(t);naturalProgress(gen)
  if tc.event!=""{Lifecycle(2,tc.event)}
  Media(1,2,50000,true,false,true,false,true,true,true,true)
  g:=live.diagnostic
  if g.Natural.Invalid!="playback_interrupted"||g.Interruption.Classification!=tc.want||g.Interruption.Generation!=gen||g.Interruption.Before.Buffering||!g.Interruption.After.Buffering{t.Fatalf("bad interruption %+v",g.Interruption)}
  if NaturalCanArm(2,true){t.Fatal("diagnostics relaxed gate")}
 })}
}
func TestNormalCloseDoesNotInventPlaybackInterruption(t *testing.T){
 beginGateTest(t,"preflight");gen:=naturalCandidate(t);naturalProgress(gen)
 Lifecycle(2,"player_close_request");Lifecycle(2,"source_stop");NaturalClosed(gen)
 if live.diagnostic.Interruption.At!=0||live.diagnostic.Natural.Invalid!=""{t.Fatal("normal teardown reported as playback failure")}
}
func TestLifecycleCapacityAndForeignSourceAreExplicit(t *testing.T){
 beginGateTest(t,"preflight");gen:=naturalCandidate(t);naturalProgress(gen);Lifecycle(99,"player_close_request")
 Media(1,2,50000,true,true,true,true,true,true,true,true)
 if live.diagnostic.Interruption.Classification!="buffering_without_observed_control"{t.Fatal("foreign close attributed")}
 for i:=0;i<200;i++{Lifecycle(2,"status_transition")};if len(live.diagnostic.Events)!=128||live.diagnostic.EventDropped==0{t.Fatal("unbounded events")}
}
func TestInterruptionSnapshotBelongsToCurrentReopenedGeneration(t *testing.T){
 beginGateTest(t,"preflight");first:=naturalCandidate(t);naturalProgress(first)
 Media(1,2,50000,true,true,true,true,true,true,true,true)
 second:=naturalCandidate(t);naturalProgress(second)
 Lifecycle(2,"decoder_error");Media(1,2,60000,true,false,true,false,false,true,true,true)
 if live.diagnostic.Interruption.Generation!=second||live.diagnostic.Interruption.Classification!="app_failure_preceded_state_loss"{t.Fatal("old generation interruption reused",live.diagnostic.Interruption)}
}

func TestPreviousGenerationCloseCannotExplainNewInterruption(t *testing.T){
 beginGateTest(t,"preflight");first:=naturalCandidate(t);naturalProgress(first);Lifecycle(2,"player_close_request")
 second:=naturalCandidate(t);naturalProgress(second);Media(1,2,50000,true,true,true,true,true,true,true,true)
 if live.diagnostic.Interruption.Generation!=second||live.diagnostic.Interruption.Classification!="buffering_without_observed_control"{t.Fatal("stale close attributed",live.diagnostic.Interruption)}
}
