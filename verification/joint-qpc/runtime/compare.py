"""Local-only ON/OFF/OFF/ON comparison; all runs use the same phase instrumentation."""
import argparse, hashlib, json, math, os, subprocess, sys
from collections import Counter
from pathlib import Path
from analyze import analyze, START, END
ROOT=Path(__file__).resolve().parent
APP='MyGoComparison.exe'
STUDY='overlay-follow-visible-list-abba-v042-v4.2-acq3-clock'
PLAN={'A1':7,'B1':2,'B2':2,'A2':7}
def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def load(p):return json.loads(p.read_bytes())
def write(p,v):
 with p.open('x',encoding='utf-8') as f:json.dump(v,f,indent=2,allow_nan=False)
def verify(root):
 seen=set()
 for line in (root/'SHA256SUMS').read_text().splitlines():
  stamp,name=line.split('  ',1);p=Path(name)
  if name in seen or p.is_absolute() or '..' in p.parts or digest(root/p)!=stamp:raise ValueError('kit checksum mismatch')
  seen.add(name)
 if not {APP,'compare.py','analyze.py'}<=seen:raise ValueError('incomplete kit')
 return digest(root/APP)
def report(doc,flags):
 r=analyze(doc,'phases',expected=(flags,640,480,1044,661))
 if doc.get('Purpose')!='compare':r['problems'].append('preflight or unrecognized purpose is not comparison evidence');r['valid']=False
 core=[x for x in doc['Rows'] if START<=x['Draw']['MediaUS']<=END]
 rects=set();sources=set();issues=[]
 arm=doc.get('Readiness',{})
 from acquisition import analyze as acquisition_analyze
 acquisition=acquisition_analyze(doc,include_intervals=True);r['acquisition']=acquisition
 if acquisition['mode']=='boundary' and (acquisition['status']!='observed' or not acquisition.get('matched_submit_attempts')):issues.append('acquisition recording incomplete or unmatched')
 if arm.get('Revision')!='v042-v4.2-acq1':issues.append('wrong diagnostic revision')
 from activity_checks import activity_report
 actual=activity_report(core,flags);r['actual_activity']=actual
 issues+=actual['problems']
 r['interruption']=arm.get('Interruption');r['lifecycle']=arm.get('Events',[]);r['event_dropped']=arm.get('EventDropped',0)
 from natural_checks import problems as natural_problems
 issues+=natural_problems(arm.get('Natural',{}),arm.get('ArmHost'),arm.get('ArmSource'),arm.get('ArmChain'))
 if arm.get('ExpectedFlags')!=flags or arm.get('Version')!=4 or not arm.get('Armed') or not arm.get('ArmValid') or arm.get('ArmGeneration',0)<=0 or not 0<=arm.get('ArmMediaUS',-1)<=2e6:issues.append('explicit prepared v4 arm required')
 for x in core:
  d=x['Draw'];m=d.get('Comparison',{});rect=m.get('Rect',[])
  if m.get('NaturalGeneration')!=arm.get('Natural',{}).get('Generation') or not m.get('NaturalVerified'):issues.append('core row lacks verified natural generation')
  if m.get('ArmGeneration')!=arm.get('ArmGeneration') or x['At']<arm.get('ArmAt',0) or d['Host']!=arm.get('ArmHost') or d['Source']!=arm.get('ArmSource') or x['Chain']!=arm.get('ArmChain') or rect!=arm.get('ArmRect'):issues.append('core row differs from armed identity/geometry')
  if (m.get('Source')!=d['Source'] or not m.get('High') or not m.get('FromStart') or m.get('Rate')!=1
      or not d['ClockAt']<=m.get('GeometryAt',-1)<=d['At']):issues.append('missing/current-frame protocol or geometry evidence');continue
  if len(rect)!=12 or any(type(v) not in (int,float) or not math.isfinite(v) for v in rect) or min(rect[i] for i in (2,3,6,7,10,11))<=0:
   issues.append('invalid geometry');continue
  rects.add(tuple(rect));sources.add(m['Source'])
 if len(rects)!=1 or len(sources)!=1:issues.append('geometry or source changed/missing')
 counts=r.get('activity_counts') or {}
 if flags==2 and any(counts.get(k,0) for k in ('overlay_calls','overlay_labels_built','comment_scroll')):issues.append('OFF activity was not skipped')
 if flags==7 and not all(counts.get(k,0)>0 for k in ('overlay_calls','overlay_labels_built','comment_scroll')):issues.append('ON activity not observed')
 acq_intervals={tuple(x['submit_seq']):x for x in acquisition.pop('submit_intervals',[])}
 for m in r.get('long',[]):
  m['acquisition_attempts']=acq_intervals.get(tuple(m.get('submit_seq',[])),{'status':'unmatched_no_attribution'})
  keys=sum(m['phase_us'].get(k,0) for k in ('mf_write_key','gpu_read_key'))
  m['acquisition_budget_us']=keys
  m['gap_class']=('acquisition_budget_le10ms' if keys<=10000 else 'acquisition_budget_ge100ms' if keys>=100000 else 'mixed_budget')
 r['gap_classes']=dict(Counter(m['gap_class'] for m in r.get('long',[])))
 r['rectangles_seen']=[list(v) for v in sorted(rects)]
 r['problems']+=sorted(set(issues));r['valid']=r['valid'] and not issues
 return r

def assess(runs):
 if not runs:return {'decision':'incomplete_do_not_compare'}
 if any(not r['valid'] for r in runs.values()):return {'decision':'invalid_do_not_compare'}
 if len({tuple(r['rectangles_seen'][0]) for r in runs.values()})!=1:return {'decision':'geometry_mismatch_do_not_compare'}
 speeds=[r['effective_media_seconds_per_wall_second'] for r in runs.values()]
 if not .98<=min(speeds)<=max(speeds)<=1.02:return {'decision':'media_rate_mismatch_do_not_compare'}
 if len(runs)<4:return {'decision':'incomplete_do_not_compare','first_pair':{k:{f:runs[k][f] for f in ('long_count','long_rate_per_1000','gap_classes','actual_activity')} for k in ('A1','B1') if k in runs},'causal_conclusion':False}
 a=[runs[k]['long_rate_per_1000'] for k in ('A1','A2')];b=[runs[k]['long_rate_per_1000'] for k in ('B1','B2')]
 # Descriptive separation only. Four nonrandomized runs cannot establish causality.
 separated=max(b)<min(a)
 return {'decision':'lower_off_rate_in_both_pairs' if separated else 'no_consistent_rate_separation',
  'on_rates_per_1000':a,'off_rates_per_1000':b,'causal_conclusion':False,'fix_verified':False}
def review(root,series):
 binary=verify(root);runs={};profiles=set();acquire_modes=set();clock_modes=set()
 for key,flags in PLAN.items():
  p=series/(key+'.run.json')
  if not p.exists():break
  meta=load(p);raw=series/(key+'.json')
  if len(meta.get('preflight_trace_sha256',''))!=64 or meta.get('study')!=STUDY or meta.get('trial')!=key or meta.get('flags')!=flags or meta.get('binary')!=binary or meta.get('exit')!=0 or meta.get('trace_sha256')!=digest(raw):raise ValueError('receipt/trace mismatch: '+key)
  profiles.add(meta.get('profile'));capture=load(raw)
  from bridge_tools import verify_mode
  clock_modes.add(verify_mode(capture,meta))
  mode=capture.get('Acquisition',{}).get('Mode');acquire_modes.add(mode)
  if mode!=meta.get('acquire_mode','off'):raise ValueError('trace/receipt acquisition mode mismatch')
  r=report(capture,flags)
  if meta.get('clock_mode')=='qpc-native':
   windows=capture['Joint']['Windows']
   r['joint_windows']=[{'reason':w['Reason'],'assessment':w['Assessment']} for w in windows]
   r['joint_window_status']='retained' if windows else 'no_window_retained_no_attribution'
  note=series/(key+'.note.json')
  if not note.exists() or load(note)!={'operator':'clean','trace_sha256':digest(raw)}:r['problems'].append('operator receipt missing or not clean');r['valid']=False
  runs[key]=r
 if any((series/(k+'.run.json')).exists() for k in PLAN if k not in runs):raise ValueError('nonconsecutive trials')
 if len(profiles)>1:raise ValueError('profile selection changed')
 if len(clock_modes)>1:raise ValueError('QPC mode changed within series')
 if len(acquire_modes)>1:raise ValueError('acquisition mode changed within series')
 return {'study':STUDY,'clock_mode':next(iter(clock_modes),None),'runs':runs,'assessment':assess(runs)}
def environment(profile,trace,acquire_mode="boundary",clock_mode="off",joint_series=False):
 if clock_mode not in ('off','qpc','qpc-native') or (clock_mode!='off' and acquire_mode!='boundary'):raise ValueError('QPC clock requires boundary mode')
 if acquire_mode not in ("off","boundary"):raise ValueError("invalid acquisition mode")
 env=os.environ.copy()
 # Reject every unrelated MYGO override; only this launcher enables diagnostics.
 if any(v for k,v in env.items() if k.upper().startswith('MYGO_')):raise ValueError('launch from an environment without MYGO overrides')
 if profile:
  for key,sub in (('APPDATA','roaming'),('LOCALAPPDATA','local')):
   p=profile/sub
   if not p.is_dir():raise ValueError('existing profile requires roaming and local')
   env[key]=str(p.resolve())
 if not all(env.get(k) for k in ('APPDATA','LOCALAPPDATA')):raise ValueError('profile selection missing')
 roots=[os.path.normcase(os.path.abspath(env[k])) for k in ('APPDATA','LOCALAPPDATA')]
 selection=hashlib.sha256(json.dumps(roots).encode()).hexdigest()
 env.update(MYGO_ACQUIRE_CLOCK=clock_mode,MYGO_ACQUIRE_OBSERVE=acquire_mode,MYGO_NATURAL_HIGH_START='1',MYGO_NATURAL_MODE='phases',MYGO_NATURAL_PATH=str(trace.resolve()))
 if clock_mode=="qpc-native" and not joint_series:raise ValueError("native QPC requires joint series")
 if joint_series:
  if clock_mode not in ("qpc","qpc-native") or acquire_mode!="boundary":raise ValueError("joint series requires existing boundary/qpc mode")
  env["MYGO_JOINT_SERIES"]="1"
 return env,selection

def main():
 p=argparse.ArgumentParser(description=__doc__);sub=p.add_subparsers(dest='command',required=True)
 sub.add_parser('verify')
 s=sub.add_parser('run');s.add_argument('trial',choices=PLAN);s.add_argument('--series',type=Path,required=True);s.add_argument('--existing-profile',type=Path);s.add_argument('--preflight',type=Path,required=True);s.add_argument('--acquire-mode',choices=('off','boundary'),default='boundary');s.add_argument('--clock-mode',choices=('off','qpc','qpc-native'),default='off');s.add_argument('--joint-series',choices=('off','on'),default='off')
 s=sub.add_parser('note');s.add_argument('trial',choices=PLAN);s.add_argument('--series',type=Path,required=True);s.add_argument('--operator',choices=('clean','interacted','unknown'),required=True)
 s=sub.add_parser('review');s.add_argument('--series',type=Path,required=True);s.add_argument('--output',type=Path,required=True)
 a=p.parse_args()
 try:
  if a.command=='verify':print(verify(ROOT));return 0
  if a.command=='run':
   if os.name!='nt':raise ValueError('playback collection requires Windows; offline review is portable')
   binary=verify(ROOT);series=a.series.resolve();series.mkdir(parents=True,exist_ok=True)
   previous=list(PLAN)[:list(PLAN).index(a.trial)]
   if previous:
    saved=review(ROOT,series)
    if list(saved['runs'])!=previous or any(not r['valid'] for r in saved['runs'].values()) or saved['assessment']['decision'] in ('geometry_mismatch_do_not_compare','media_rate_mismatch_do_not_compare'):raise ValueError('prior run invalid or incomplete; stop series')
   raw=series/(a.trial+'.json');meta=series/(a.trial+'.run.json')
   if raw.exists() or meta.exists():raise ValueError('trial already exists')
   env,profile=environment(a.existing_profile,raw,a.acquire_mode,a.clock_mode,a.joint_series=="on")
   if previous and load(series/'A1.run.json')['profile']!=profile:raise ValueError('profile selection changed')
   from preflight import review as review_preflight
   pre=review_preflight(ROOT,a.preflight)
   if pre.get('clock_mode','off')!=a.clock_mode:raise ValueError('matching QPC preflight required')
   if previous and load(series/'A1.run.json').get('clock_mode','off')!=a.clock_mode:raise ValueError('QPC mode changed within series')
   if pre.get('acquire_mode')!=a.acquire_mode:raise ValueError('matching acquisition preflight required')
   if previous and load(series/'A1.run.json').get('acquire_mode','off')!=a.acquire_mode:raise ValueError('acquisition mode changed within series')
   if pre['trial']!=a.trial or not pre['valid'] or pre['profile']!=profile or pre['binary']!=binary or pre['flags']!=PLAN[a.trial]:raise ValueError('matching successful short preflight required')
   arm_receipt=series/(a.trial+'.arm.json')
   env.update(MYGO_COMPARE_PURPOSE='compare',MYGO_COMPARE_FLAGS=str(PLAN[a.trial]),MYGO_ARM_PATH=str(arm_receipt))
   stamp=dict(clock_mode=a.clock_mode,joint_series=a.joint_series,acquire_mode=a.acquire_mode,preflight_trace_sha256=pre['trace_sha256'],study=STUDY,trial=a.trial,flags=PLAN[a.trial],binary=binary,profile=profile,exit=None)
   write(meta,stamp)
   print('Use native player, high quality, 640x480, 1046x694 outer window. Keep list visible. '+('Danmaku and follow ON.' if PLAN[a.trial]==7 else 'Danmaku and follow OFF.')+' Open target naturally in initial High/paused mode; NEVER SEEK. Press Ctrl+Alt+F9 to arm at the near-zero native frame, then Play, or arm during verified early progression. Preparation has no deadline. Settle before media 105 s, leave untouched 138–244 s, close normally.',flush=True)
   proc=subprocess.Popen([str(ROOT/APP)],cwd=ROOT,env=env)
   announced=None
   while proc.poll() is None:
    ack={}
    if arm_receipt.exists():
     try:ack=load(arm_receipt)
     except (OSError,ValueError):pass
    reason=ack.get('ArmReason')
    if reason and reason!=announced:print('Arm:',reason,flush=True);announced=reason
    if ack.get('Version')==4 and ack.get('Armed') and ack.get('ArmValid') and not ack.get('WriteError'):
     print('ARMED: use ordinary Play. Preparation polling ends now; leave 138–244 s untouched.',flush=True);break
    try:proc.wait(timeout=.25)
    except subprocess.TimeoutExpired:pass
   code=proc.wait()
   stamp.update(exit=code,trace_sha256=digest(raw) if raw.exists() else None)
   tmp=series/(a.trial+'.completed.tmp');write(tmp,stamp);tmp.replace(meta)
   if code or not raw.exists():raise ValueError('collection failed; stop series')
   print('Collection saved locally. Record operator note, then review before next trial.');return 0
  if a.command=='note':
   raw=a.series/(a.trial+'.json');write(a.series/(a.trial+'.note.json'),dict(operator=a.operator,trace_sha256=digest(raw)));return 0
  result=review(ROOT,a.series);write(a.output,result);print(json.dumps(result['assessment']))
  return 0 if result['runs'] and all(r['valid'] for r in result['runs'].values()) else 3
 except (OSError,ValueError,KeyError,TypeError,IndexError,OverflowError) as e:p.exit(2,'Comparison stopped: '+str(e)+'\n')
if __name__=='__main__':sys.exit(main())
