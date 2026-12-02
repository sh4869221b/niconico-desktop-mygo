"""Strict local-only QPC bridge validation. No ETL collection or scheduler inference."""
import argparse,json
from fractions import Fraction
from pathlib import Path

def integer(v):
 if type(v) is int:return v
 if isinstance(v,str) and v.isdecimal():return int(v)
 raise ValueError('exact integer/decimal-string required')
def legacy_validate(doc):
 a=doc['Acquisition'];b=a['Bridge'];rows=a['Rows']
 if b.get('Mode')!='qpc':raise ValueError('bridge not enabled')
 if not b.get('Bound') or integer(b['Invalid'])!=0 or integer(b['Failures'])!=0:raise ValueError('invalid bridge/lifetime/stamps')
 if len(b.get('Nonce',''))!=32 or any(c not in '0123456789abcdef' for c in b['Nonce']):raise ValueError('invalid run nonce')
 for key in ('PID','TID','ProcessCreated','ThreadCreated'):
  if integer(b[key])<=0:raise ValueError('missing actual identity: '+key)
 f=integer(b['Frequency'])
 if f<=0 or integer(b['EndFrequency'])!=f:raise ValueError('QPC frequency mismatch')
 for k in ('Dropped','PendingConflicts','BoundaryMissing'):
  if integer(a[k])!=0:raise ValueError('acquisition loss/conflict: '+k)
 if not rows or integer(a['Started'])!=len(rows) or integer(a['Total'])!=len(rows) or integer(b['Attempts'])!=len(rows):raise ValueError('incomplete bridge attempt coverage')
 start,end=b['Begin'],b['End'];lo=None;hi=None
 for c in (start,end):
  before,qpc,after=(integer(c[k]) for k in ('BeforeNS','QPC','AfterNS'))
  if qpc<=0 or before>after:raise ValueError('invalid clock calibration bracket')
  left,right=Fraction(before)-Fraction(qpc*10**9,f),Fraction(after)-Fraction(qpc*10**9,f)
  lo=left if lo is None else max(lo,left);hi=right if hi is None else min(hi,right)
 # Separate clock consistency check. This tolerance is NOT a guessed ETW offset.
 if lo>hi+100000:raise ValueError('QPC/Go monotonic clock skew exceeds bracket + 100us tolerance')
 lo-=100000;hi+=100000
 if integer(end['QPC'])<integer(start['QPC']):raise ValueError('QPC regressed')
 seen=set();previous=0;previous_return=0;operations={8:0,9:0};roles={1:0,2:0};out=[]
 for e in rows:
  seq=integer(e['Seq']);en,ret=integer(e['QPCEnter']),integer(e['QPCReturn'])
  if seq in seen or seq<=previous:raise ValueError('attempt sequence conflict')
  seen.add(seq);previous=seq
  if not all(e.get(k) is True for k in ('BridgeValid','QPCEnterOK','QPCReturnOK')) or integer(e['NativeCalls'])!=1:raise ValueError('missing direct boundary')
  if integer(e['TIDEnter'])!=integer(b['TID']) or integer(e['TIDReturn'])!=integer(b['TID']):raise ValueError('native TID differs from verified lifetime')
  if en<previous_return:raise ValueError('native QPC regressed across attempts')
  previous_return=ret
  if not integer(start['QPC'])<=en<=ret<=integer(end['QPC']):raise ValueError('native QPC outside verified run')
  outer,nin,nout,exit=(integer(e[k]) for k in ('OuterEnter','NativeEnter','NativeReturn','OuterExit'))
  if not outer<=nin<=nout<=exit or e.get('Nested'):raise ValueError('invalid native/wrapper bracket')
  # Both direct samples must fit the Go-native bracket under the calibration range.
  left=max(lo,Fraction(nin)-Fraction(en*10**9,f),Fraction(nin)-Fraction(ret*10**9,f))
  right=min(hi,Fraction(nout)-Fraction(en*10**9,f),Fraction(nout)-Fraction(ret*10**9,f))
  if left>right:raise ValueError('native QPC/Go bracket inconsistency')
  op,role=integer(e['Operation']),integer(e['Role'])
  if op not in operations or role not in roles:raise ValueError('unknown native role/operation')
  operations[op]+=1;roles[role]+=1
  if not native_only:out.append(dict(attempt=seq,role=role,operation=op,native_qpc_ticks=str(ret-en),native_ms=float(Fraction((ret-en)*1000,f))))
 return dict(schema='mygo-qpc-summary-v1',clock='direct_QPC',frequency=str(f),attempts=len(rows),operations=operations,roles=roles,intervals=out,ready_ms=None,gpu_wait_ms=None,raw_identity_exported=False,scheduler_evidence=False,comparison_adoption_checked=False,clock_consistency_tolerance_ns=100000)
def unused_qpc_zero(value):
 # Go encodes int64 with the JSON string tag. Require a present, canonical zero.
 return (type(value) is str and value == '0') or (type(value) is int and value == 0)

def native_evidence(doc, *, native_only=False):
 a=doc['Acquisition'];b=a['Bridge'];rows=a['Rows'];f=integer(b['Frequency'])
 if b.get('Mode')!=('qpc-native' if native_only else 'qpc') or not b.get('Bound') or integer(b['Invalid'])!=0 or integer(b['Failures'])!=0:raise ValueError('invalid native bridge/lifetime')
 if f<=0 or integer(b['EndFrequency'])!=f:raise ValueError('QPC frequency mismatch')
 if len(b.get('Nonce',''))!=32 or any(c not in '0123456789abcdef' for c in b['Nonce']):raise ValueError('invalid run nonce')
 for k in ('PID','TID','ProcessCreated','ThreadCreated'):
  if integer(b[k])<=0:raise ValueError('missing actual identity: '+k)
 for k in ('Dropped','PendingConflicts','BoundaryMissing'):
  if integer(a[k])!=0:raise ValueError('acquisition loss/conflict: '+k)
 if not rows or integer(a['Started'])!=len(rows) or integer(a['Total'])!=len(rows) or integer(b['Attempts'])!=len(rows):raise ValueError('incomplete native attempt coverage')
 start,end=integer(b['Begin']['QPC']),integer(b['End']['QPC']);previous=0;last=start;out=[];operations={8:0,9:0};roles={1:0,2:0}
 if start<=0 or end<start:raise ValueError('invalid QPC run bounds')
 for e in rows:
  seq,en,ret=(integer(e[k]) for k in ('Seq','QPCEnter','QPCReturn'))
  if seq<=previous or not last<=en<=ret<=end:raise ValueError('nonmonotonic native sequence/QPC')
  if native_only and (previous and seq != previous + 1):
   raise ValueError('missing native attempt sequence')
  if native_only and (
     not all(unused_qpc_zero(e.get(k)) for k in ('GoEnterBeforeQPC','GoReturnAfterQPC'))
     or e.get('GoEnterOK') is not False or e.get('GoReturnOK') is not False):
   raise ValueError('native-only attempt contains an invalid or nonzero Go/QPC bracket')
  previous,last=seq,ret
  if not all(e.get(k) is True for k in ('BridgeValid','QPCEnterOK','QPCReturnOK')) or integer(e['NativeCalls'])!=1 or e.get('Nested'):raise ValueError('missing or ambiguous native boundary')
  if integer(e['TIDEnter'])!=integer(b['TID']) or integer(e['TIDReturn'])!=integer(b['TID']):raise ValueError('native TID differs from verified lifetime')
  op,role=integer(e['Operation']),integer(e['Role'])
  if op not in operations or role not in roles:raise ValueError('unknown role/operation')
  operations[op]+=1;roles[role]+=1
  if not native_only:out.append(dict(attempt=seq,role=role,operation=op,native_qpc_ticks=str(ret-en),native_ms=float(Fraction((ret-en)*1000,f))))
 return dict(schema='mygo-qpc-summary-v3',clock='direct_QPC',frequency=str(f),attempts=len(rows),operations=operations,roles=roles,intervals=out,native_qpc_valid=True,ready_ms=None,gpu_wait_ms=None,raw_identity_exported=False,scheduler_evidence=False,comparison_adoption_checked=False)

def read_bracket(before,after,ok,f,start,end,label):
 a,z=integer(before),integer(after)
 if ok is not True or not start<=a<=z<=end:raise ValueError('invalid QPC-Go-QPC read bracket: '+label)
 width=Fraction((z-a)*10**9,f)
 if width>100000:raise ValueError('QPC-Go-QPC read uncertainty exceeds unchanged 100us limit: '+label)
 return width

def clock_shape(doc):
 b=doc['Acquisition']['Bridge'];f=integer(b['Frequency']);points=[(integer(b['BeginRead']['GoNS']),integer(b['BeginRead']['QPCBefore']),integer(b['BeginRead']['QPCAfter']))]
 for e in doc['Acquisition']['Rows']:
  points.extend([(integer(e['NativeEnter']),integer(e['GoEnterBeforeQPC']),integer(e['QPCEnter'])),(integer(e['NativeReturn']),integer(e['QPCReturn']),integer(e['GoReturnAfterQPC']))])
 points.append((integer(b['EndRead']['GoNS']),integer(b['EndRead']['QPCBefore']),integer(b['EndRead']['QPCAfter'])))
 repeats=0;steps=[]
 for a,z in zip(points,points[1:]):
  if z[0]<a[0]:raise ValueError('Go monotonic label regressed')
  if z[0]==a[0] and z[1]>a[2]:repeats+=1
  if z[0]>a[0]:steps.append(z[0]-a[0])
 return dict(repeated_go_labels_with_qpc_progress=repeats,smallest_observed_positive_go_step_ns=min(steps) if steps else None,observed_step_is_not_a_resolution_bound=True,two_endpoints_do_not_distinguish_quantization_from_rate_drift=True)

def validate(doc):
 b=doc['Acquisition']['Bridge']
 if not b.get('Method'):return legacy_validate(doc) # old captures retain old rejection, never upgraded
 if b['Method']!='qpc-go-qpc-v3':raise ValueError('unsupported clock method')
 r=native_evidence(doc);f=integer(b['Frequency']);start=integer(b['Begin']['QPC']);end=integer(b['EndRead']['QPCAfter'])
 if not start<=integer(b['BeginRead']['QPCBefore'])<=integer(b['BeginRead']['QPCAfter'])<=integer(b['End']['QPC'])<=integer(b['EndRead']['QPCBefore'])<=end:raise ValueError('calibration sample acquisition order mismatch')
 if integer(b['ReadFailures'])!=0:raise ValueError('Go read probe failures')
 widths=[]
 for name in ('BeginRead','EndRead'):
  c=b[name];integer(c['GoNS']);widths.append(read_bracket(c['QPCBefore'],c['QPCAfter'],c['OK'],f,start,end,name))
 previous_go_read=integer(b['BeginRead']['QPCAfter'])
 for e in doc['Acquisition']['Rows']:
  if integer(e['GoEnterBeforeQPC'])<previous_go_read:raise ValueError('Go read QPC order mismatch')
  previous_go_read=integer(e['GoReturnAfterQPC'])
  if previous_go_read>integer(b['End']['QPC']):raise ValueError('Go read after run end')
  outer,nin,nout,exit=(integer(e[k]) for k in ('OuterEnter','NativeEnter','NativeReturn','OuterExit'))
  if not outer<=nin<=nout<=exit:raise ValueError('Go event order inconsistent')
  widths.append(read_bracket(e['GoEnterBeforeQPC'],e['QPCEnter'],e.get('GoEnterOK') is True and e.get('QPCEnterOK') is True,f,start,end,'native-enter/'+str(e['Seq'])))
  widths.append(read_bracket(e['QPCReturn'],e['GoReturnAfterQPC'],e.get('GoReturnOK') is True and e.get('QPCReturnOK') is True,f,start,end,'native-return/'+str(e['Seq'])))
  if integer(e['GoReturnAfterQPC'])>end:raise ValueError('Go read outside run')
 try:
  legacy_validate(doc);legacy=dict(valid=True,reason='legacy constant-offset check passed; not used for v3 association')
 except (ValueError,KeyError,TypeError) as e:legacy=dict(valid=False,reason=str(e))
 r.update(clock_observation=clock_shape(doc),method=b['Method'],go_read_event_association_valid=True,max_go_read_uncertainty_ns=float(max(widths)),go_read_uncertainty_limit_ns=100000,legacy_100us_constant_offset_check=legacy,arbitrary_go_value_to_qpc_conversion_available=False,old_failed_capture_reclassified=False)
 return r

def validate_native_joint(capture):
 """Admit only new native-QPC evidence. Legacy Go/QPC verdicts stay separate."""
 a = capture['Acquisition']
 b = a['Bridge']
 if b.get('Method') != 'native-qpc-v1' or integer(b['ReadFailures']) != 0:
  raise ValueError('wrong native QPC method')
 for name in ('BeginRead', 'EndRead'):
  bracket = b.get(name)
  if (not isinstance(bracket, dict)
      or not all(unused_qpc_zero(bracket.get(k)) for k in ('QPCBefore', 'GoNS', 'QPCAfter'))
      or bracket.get('OK') is not False):
   raise ValueError('native QPC capture contains an invalid or nonzero legacy bracket')
 native_evidence(capture, native_only=True)
 j = capture['Joint']
 hz = integer(b['Frequency'])
 span = integer(b['End']['QPC']) - integer(b['Begin']['QPC'])
 origin = integer(j['OriginFromBridge'])
 if j.get('Schema') != 'mygo-joint-native-qpc-v1' or j.get('Enabled') is not True or integer(j['Hz']) != hz or not 0 <= origin <= span:
  raise ValueError('wrong native joint axis')
 for name in ('Overflow', 'PendingOverflow', 'InvalidFences', 'ContextChanges', 'WriterMismatch', 'PreAnchor'):
  if integer(j[name]) != 0:
   raise ValueError('native joint loss or context invalid: ' + name)
 for name in ('Dropped', 'Unresolved'):
  if list(map(integer, j[name])) != [0, 0, 0]:
   raise ValueError('native joint loss: ' + name)
 counts = list(map(integer, j['Sequences']))
 if len(counts) != 3 or min(counts) <= 0:
  raise ValueError('native joint stream missing')
 # The existing DXGI verifier still owns present-ID matching. Check here
 # that usable DXGI observations and the native stream share the frequency.
 dxgi = [row['Stats'] for row in capture['Rows'] if row['Stats']['IDHR'] == row['Stats']['StatsHR'] == 0
         and row['Stats']['QPC'] > 0 and row['Stats']['SyncRefresh'] == row['Stats']['Refresh']]
 if not dxgi or any(integer(stats['Hz']) != hz for stats in dxgi):
  raise ValueError('native joint and DXGI frequency mismatch or missing statistics')
 windows = j['Windows']
 if len(windows) > integer(j['WindowCapacity']):
  raise ValueError('native joint window capacity exceeded')
 for window in windows:
  if not window['PreComplete'] or not window['PostComplete'] or integer(window['Overflow']) or list(map(integer, window['Missing'])) != [0, 0, 0] or list(map(integer, window['Dropped'])) != [0, 0, 0]:
   raise ValueError('native joint window incomplete')
  previous = {}
  for event in window['Events']:
   stream, seq, lo, hi = (integer(event[k]) for k in ('Stream', 'Seq', 'Lo', 'Hi'))
   if not 0 <= stream < 3 or not 0 < seq <= counts[stream] or not 0 <= lo == hi <= span - origin:
    raise ValueError('native joint event invalid')
   if stream in previous:
    prior_seq, prior_at = previous[stream]
    if seq != prior_seq + 1 or lo < prior_at:
     raise ValueError('native joint window sequence discontinuity')
   previous[stream] = (seq, lo)
  if set(previous) != {0, 1, 2}:
   raise ValueError('native joint window stream missing')


def verify_mode(capture,meta):
 mode=capture.get('Acquisition',{}).get('Bridge',{}).get('Mode') or 'off'
 if mode not in ('off','qpc','qpc-native') or mode!=meta.get('clock_mode','off'):raise ValueError('QPC trace/receipt mode mismatch')
 if mode=='qpc':validate(capture)
 if mode=='qpc-native':
  if meta.get('joint_series')!='on':raise ValueError('native QPC requires joint series')
  validate_native_joint(capture)
 return mode

def match_etw_identity(doc,etw):
 """Local precondition only; not an ETL decoder or loss/coverage validator."""
 native_evidence(doc);b=doc['Acquisition']['Bridge']
 for field in ('PID','TID','ProcessCreated','ThreadCreated','Frequency'):
  if integer(b[field])!=integer(etw[field]):raise ValueError('ETW clock/lifetime mismatch: '+field)
 if b['Nonce']!=etw['Nonce']:raise ValueError('ETW export run association mismatch')
 if etw.get('Clock')!='raw_QPC':raise ValueError('ETW timestamp clock is not verified raw QPC')
 return True

def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('capture',type=Path);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
 try:
  r=validate(json.loads(a.capture.read_bytes()))
  with a.output.open('x',encoding='utf-8') as f:json.dump(r,f,indent=2,allow_nan=False)
  return 0
 except (OSError,ValueError,KeyError,TypeError) as e:p.exit(2,'QPC validation stopped: '+str(e)+'\n')
if __name__=='__main__':raise SystemExit(main())
