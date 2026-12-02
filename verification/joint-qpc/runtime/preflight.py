"""Short, local-only recording-path check; never comparison evidence."""
import argparse,json,subprocess,time,sys,os
from pathlib import Path
from compare import ROOT,APP,PLAN,verify,environment,load,write,digest
from analyze import PHASES,COUNTERS
REASONS=('host','source','target','confirmed','playing','ready','not_buffering','range')
def explain(g):
 v=g.get('Last',{});m=v.get('Input',{});source=m.get('Source',0);render=g.get('LastTargetRenderer',v)
 checks={'media_seen':g.get('MediaCalls',0)>0,'target':m.get('Target',False),'positive_host':m.get('Host',0)>0,'positive_source':source>0,
 'playing':m.get('Playing',False),'confirmed':m.get('Confirmed',False),'ready':m.get('Ready',False),
 'raw_ready':v.get('RawReady',False),'not_preparing':not v.get('Preparing',True),'not_buffering':not m.get('Buffering',True),
 'high':v.get('High',False),'natural_verified':g.get('Natural',{}).get('Verified',False),'zero_seeks':all(g.get('Natural',{}).get(k,-1)==0 for k in ('AppSeeks','SeekRequests','APISeeks','ImplicitSeeks')),
 'from_start_confirmed':v.get('FromStart',False),'rate_one':v.get('Rate')==1,'layout':v.get('LayoutOK',False),
 'flags':m.get('Flags')==g.get('ExpectedFlags'),'video_size':(v.get('VideoW'),v.get('VideoH'))==(640,480),
 'client_size':(render.get('W'),render.get('H'))==(1044,661),'in_short_window':0<=m.get('MediaUS',-1)<=20e6,
 'host_renderer_match':m.get('Host',0)>0 and m.get('Host')==render.get('RendererHost'),
 'geometry':len(v.get('Rect',[]))==12 and all(v['Rect'][i]>0 for i in (2,3,6,7,10,11)),
 'draw_progress':g.get('WatchingDraws',0)>0,'submit_progress':g.get('Rows',0)>0,
 'dxgi_progress':g.get('StatsGood',0)>0,'gpu_progress':g.get('GPURecorded',0)>0,'armed':g.get('Armed',False),'arm_valid':g.get('ArmValid',False),'arm_generation':g.get('ArmGeneration',0)>0}
 return {'revision':g.get('Revision'),'interruption':g.get('Interruption'),'lifecycle':g.get('Events',[]),'event_dropped':g.get('EventDropped',0),'last_status':g.get('LastStatus'),'natural_start':g.get('Natural',{}),'phase':phase(g)[0],'arm_reason':g.get('ArmReason'),'arm_attempts':g.get('ArmAttempts',0),'arm_at':g.get('ArmAt',0),'playback_started_at':g.get('PlaybackStartedAt',0),'measurement_at':g.get('MeasurementAt',0),'conditions':checks,'currently_false':[k for k,v in checks.items() if not v],
 'rejected_calls_by_branch':dict(zip(REASONS,g.get('Reject',[0]*8))),
 'core_rejected_calls_by_branch':dict(zip(REASONS,g.get('CoreReject',[0]*8))),'last_core_state':g.get('LastCore'),
 'progress':{k:g.get(k,0) for k in ('MediaCalls','CoreMediaCalls','Accepted','CoreAccepted','HostFrames','MatchedHostFrames','RendererBinds','RenderCalls','MatchedRendererCalls','UnmatchedRendererCalls','DrawCalls','DrawSuccess','WatchingDraws','DrawingCalls','SubmitSites','WatchingSubmits','SubmitCalls','Rows','EligibleRows','StatsGood','GPUTags','GPUAccepted','GPUResults','GPURecorded')},
 'host':m.get('Host'),'source':source,'renderer_host':render.get('RendererHost'),'last_any_renderer_host':v.get('RendererHost'),'chain':render.get('Chain'),'media_us':m.get('MediaUS')}
def phase(g):
 if g.get('Version')==4 and g.get('Armed') and g.get('ArmGeneration',0)>0 and g.get('Ready') and g.get('ArmValid') and not g.get('WriteError'):return 'READY_CLOSE_NORMALLY_NOW',False
 if not g.get('Armed'):return 'PREPARING_NO_DEADLINE',False
 if not g.get('ArmValid'):
  if g.get('Natural',{}).get('Invalid'):return 'STOP_INVALID_NATURAL_START_CLOSE_NORMALLY_NOW',False
  return 'PREPARATION_CHANGED_PAUSE_AND_REARM',False
 if not g.get('PlaybackStartedAt',0):return 'ARMED_WAIT_FOR_PLAY_NO_DEADLINE',False
 if g.get('LastAt',0)-g['PlaybackStartedAt']>=20_000_000_000:return 'STOP_MEASUREMENT_TIMEOUT_CLOSE_NORMALLY_NOW',True
 return 'MEASURING_AFTER_PLAY',False

class PlaybackWatchdog:
 # The fallback wall timer starts only after an observed post-arm playback
 # event. Stale UI receipts cannot postpone it; preparation never starts it.
 def __init__(self):self.marker=None;self.observed_at=None
 def update(self,g,now):
  state,expired=phase(g)
  marker=(g.get('ArmGeneration'),g.get('PlaybackStartedAt')) if g.get('ArmValid') and g.get('PlaybackStartedAt',0)>0 else None
  if marker!=self.marker:self.marker=marker;self.observed_at=now if marker else None
  if marker and self.observed_at is not None and now-self.observed_at>=20 and state!='READY_CLOSE_NORMALLY_NOW':return 'STOP_MEASUREMENT_TIMEOUT_CLOSE_NORMALLY_NOW',True
  return state,expired

def validate(doc,flags):
 problems=[]
 from acquisition import analyze as acquisition_analyze
 acquisition=acquisition_analyze(doc)
 if acquisition['mode']=='boundary':
  counts=acquisition['counts']
  if acquisition['status']!='observed' or not acquisition.get('matched_submit_attempts') or not acquisition.get('matched_cpu_holds') or not counts[0][0][0] or not counts[1][0][0]:problems.append('acquisition path not verified; stop before full trial')
 if doc.get('Readiness',{}).get('Revision')!='v042-v4.2-acq1':problems.append('wrong diagnostic revision')
 if doc.get('Purpose')!='preflight':problems.append('not a preflight capture')
 if doc.get('Format')!=1 or doc.get('Mode')!='phases' or doc.get('Phases')!=PHASES or doc.get('Counters')!=COUNTERS:problems.append('capture schema mismatch')
 rows=doc.get('Rows',[]);g=doc.get('Readiness',{})
 from natural_checks import problems as natural_problems
 problems+=natural_problems(g.get('Natural',{}),g.get('ArmHost'),g.get('ArmSource'),g.get('ArmChain'))
 if g.get('Version')!=4 or not (g.get('Armed') and g.get('ArmValid') and g.get('ArmGeneration',0)>0):problems.append('explicit valid v4 arm required')
 if not (0<g.get('ArmAt',0)<=g.get('PlaybackStartedAt',0)<=g.get('MeasurementAt',0)<=g.get('StableSince',0)):problems.append('preparation/measurement clock ordering invalid')
 if doc.get('Total')!=len(rows) or doc.get('Dropped')!=0 or doc.get('Invalid') or doc.get('GPUDropped')!=0:problems.append('recording loss/partition failure')
 if g.get('Purpose')!='preflight' or g.get('ExpectedFlags')!=flags or not g.get('Ready') or g.get('WriteError'):problems.append('short readiness not achieved or receipt error')
 if not all(explain(g)['conditions'].values()):problems.append('latest diagnostic conditions not ready')
 if not rows:return {'valid':False,'problems':problems+['no actual rows'],'exact_pairs':0,'diagnostic':explain(g)}
 last=rows[-1];key=tuple(last[k] for k in ('Epoch','Host','Chain'))+(last['Draw']['Source'],)
 selected=[r for r in rows if tuple(r[k] for k in ('Epoch','Host','Chain'))+(r['Draw']['Source'],)==key and r['Draw']['MediaUS']>=g.get('StableMedia',0)]
 if not selected:return {'valid':False,'problems':['no final stable rows'],'exact_pairs':0,'diagnostic':explain(g)}
 from activity_checks import activity_report
 activity=activity_report(selected,flags);problems+=activity['problems']
 rects=set();mapping={};previous=None;exact=0;prior=None
 for r in selected:
  d=r['Draw'];c=d.get('Comparison',{});rect=c.get('Rect',[])
  if not (r['Eligible'] and r['PumpThread'] and r['PresentHR']==0 and d['Flags']==flags and d['VideoW']==640 and d['VideoH']==480 and d['W']==1044 and d['H']==661
          and c.get('NaturalGeneration')==g.get('Natural',{}).get('Generation') and c.get('NaturalVerified') and c.get('ArmGeneration')==g.get('ArmGeneration') and r['At']>=g.get('ArmAt',0) and d['Host']==g.get('ArmHost') and d['Source']==g.get('ArmSource') and r['Chain']==g.get('ArmChain') and rect==g.get('ArmRect') and c.get('High') and c.get('FromStart') and c.get('Rate')==1 and c.get('Source')==d['Source'] and len(rect)==12
          and d['ClockAt']<=c.get('GeometryAt',-1)<=d['At'] and 0<=d['MediaUS']<=20e6):problems.append('preflight conditions or association differ')
  rects.add(tuple(rect))
  if prior and sum(y-x for x,y in zip(prior['Phases'],r['Phases'],strict=True))!=r['At']-prior['At']:problems.append('phase budget mismatch')
  prior=r;s=r['Stats'];mapping[s['ID']]=r
  good=s['IDHR']==s['StatsHR']==0 and s['Hz']>0 and s['SyncRefresh']==s['Refresh'] and s['QPC']>0 and s['Shown'] in mapping
  if not good:previous=None;continue
  current=mapping[s['Shown']]
  if previous:
   a,old=previous
   if s['Shown']==a['Shown']:continue
   if (s['Shown']==a['Shown']+1 and s['Refresh']>a['Refresh'] and s['Hz']==a['Hz'] and s['QPC']>a['QPC'] and current['Seq']==old['Seq']+1):exact+=1
  previous=(s,current)
 if len(selected)<30 or exact<30:problems.append('insufficient exact linked DXGI rows')
 if len(rects)!=1 or len(next(iter(rects),()))!=12:problems.append('unstable geometry')
 if selected[-1]['Draw']['MediaUS']-selected[0]['Draw']['MediaUS']<3e6:problems.append('less than three seconds of observed progression')
 if not any(tuple(x[k] for k in ('Epoch','Host','Chain'))==key[:3] and x['Frame'] in {r['Frame'] for r in selected} for x in (doc.get('GPU') or [])):problems.append('no tagged GPU sample for final source chain')
 return {'valid':not problems,'problems':sorted(set(problems)),'exact_pairs':exact,'rows':len(selected),'host_source_chain':list(key),'rectangles_seen':[list(x) for x in rects],
 'diagnostic':explain(g),'acquisition':acquisition,'actual_activity':activity,'comparison_evidence':False}
def review(root,folder):
 meta=load(folder/'completed.json');raw=folder/'capture.json'
 if not guard_acceptable(meta):raise ValueError('short preflight requires complete guarded shutdown')
 if meta.get('purpose')!='preflight' or meta.get('exit')!=0 or meta.get('timed_out',False) or meta.get('binary')!=verify(root) or meta.get('trace_sha256')!=digest(raw) or meta.get('receipt_sha256')!=digest(folder/'readiness.json'):raise ValueError('preflight receipt/trace mismatch')
 capture=load(raw)
 from bridge_tools import verify_mode
 clock_mode=verify_mode(capture,meta)
 if capture.get('Acquisition',{}).get('Mode')!=meta.get('acquire_mode','off'):raise ValueError('preflight acquisition mode mismatch')
 result=validate(capture,PLAN[meta['trial']]);result.update(clock_mode=clock_mode,acquire_mode=meta.get('acquire_mode','off'),trial=meta['trial'],binary=meta['binary'],profile=meta['profile'],flags=PLAN[meta['trial']],trace_sha256=meta['trace_sha256'])
 return result

def runtime_services():
 if os.name!='nt':raise ValueError('preflight playback requires Windows')
 from preflight_guard import OwnedChild
 return subprocess.Popen,OwnedChild,None

def launch(root,trial,folder,profile,acquire_mode="boundary",clock_mode="off",joint_series=False):
 from preflight_guard import Supervisor,ReceiptReader,Policy
 spawn,own,policy=runtime_services();policy=policy or Policy()
 binary=verify(root);folder=folder.resolve();folder.mkdir(parents=True,exist_ok=False)
 raw=folder/'capture.json';receipt=folder/'readiness.json';env,selection=environment(profile,raw,acquire_mode,clock_mode,joint_series)
 env.update(MYGO_COMPARE_PURPOSE='preflight',MYGO_COMPARE_FLAGS=str(PLAN[trial]),MYGO_READINESS_PATH=str(receipt),MYGO_PREFLIGHT_CONTROL='stdin-v1')
 meta=dict(joint_series="on" if joint_series else "off",clock_mode=clock_mode,acquire_mode=acquire_mode,purpose='preflight',trial=trial,binary=binary,profile=selection,exit=None)
 write(folder/'started.json',meta)
 print('SHORT PREFLIGHT: fixed startup15s/preparation120s/first-start-notification20s; close grace3s/reap2s. No long trial without accepted review.',flush=True)
 guard=Supervisor(policy);reader=None;g={};announced=None;proc=None
 try:
  proc=spawn([str(root/APP)],cwd=root,env=env,stdin=subprocess.PIPE)
  try:child=own(proc)
  except BaseException:
   if os.name=='nt':
    proc.kill()
    try:proc.wait(timeout=2)
    except subprocess.TimeoutExpired:pass
   raise
  guard.bind(child);reader=ReceiptReader(receipt)
  while not guard.done.wait(.025):
   g=reader.value;state,_=phase(g);guard.observe(g,state=='READY_CLOSE_NORMALLY_NOW')
   if state.startswith('STOP_'):guard.abort('readiness-stop')
   if state!=announced:announced=state
  g=reader.value
 finally:
  if reader is not None:reader.close()
  guard.cleanup()
 report=guard.report()
 meta.update(last_launcher_state=announced,last_observed=explain(g),observer_requested_stop=report['NormalCloseRequested'],observed_playback_wall_seconds=report['PlaybackElapsed'],exit=guard.code,
   trace_sha256=digest(raw) if raw.exists() else None,receipt_sha256=digest(receipt) if receipt.exists() else None,timed_out=report['DeadlineExpired'],Guard=report)
 write(folder/'completed.json',meta)
 if not guard_acceptable(meta):raise ValueError('automatic short preflight stopped/incomplete; do not begin a long trial')
 result=review(root,folder);write(folder/'review.json',result);print(json.dumps(result,ensure_ascii=False))
 if not result['valid']:raise ValueError('short preflight invalid; do not begin a long trial')
 return result

def guard_acceptable(meta):
 g=meta.get('Guard',{})
 return (g.get('Version')==1 and g.get('ShutdownConfirmed') is True and g.get('ReadyObserved') is True
   and g.get('PlaybackNotificationObserved') is True and not any(g.get(k,True) for k in ('Forced','DeadlineExpired','SupervisorError'))
   and g.get('Reason') in ('ready','natural-exit') and meta.get('exit')==0 and not meta.get('timed_out',True))

def main():
 p=argparse.ArgumentParser(description=__doc__);sub=p.add_subparsers(dest='command',required=True)
 s=sub.add_parser('run');s.add_argument('trial',choices=PLAN);s.add_argument('--folder',type=Path,required=True);s.add_argument('--existing-profile',type=Path);s.add_argument('--acquire-mode',choices=('off','boundary'),default='boundary');s.add_argument('--clock-mode',choices=('off','qpc','qpc-native'),default='off');s.add_argument('--joint-series',choices=('off','on'),default='off')
 s=sub.add_parser('review');s.add_argument('--folder',type=Path,required=True);s.add_argument('--output',type=Path,required=True)
 a=p.parse_args()
 try:
  if a.command=='run':launch(ROOT,a.trial,a.folder,a.existing_profile,a.acquire_mode,a.clock_mode,a.joint_series=="on");return 0
  result=review(ROOT,a.folder);write(a.output,result);print(json.dumps(result,ensure_ascii=False));return 0 if result['valid'] else 3
 except (OSError,ValueError,KeyError,TypeError,IndexError,OverflowError,RuntimeError) as e:p.exit(2,'Preflight stopped: '+str(e)+'\n')
if __name__=='__main__':sys.exit(main())
