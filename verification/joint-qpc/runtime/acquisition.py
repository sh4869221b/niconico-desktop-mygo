"""Offline, fail-closed interpretation of anonymous v4.2 acquisition boundaries."""
import argparse,bisect,collections,json,math,sys
from pathlib import Path
CLASSES=('S_OK','WAIT_TIMEOUT','WAIT_ABANDONED','HRESULT_FAILURE','OTHER_NONZERO')
def hr_class(hr):
 if hr==0:return CLASSES[0]
 if hr==0x102:return CLASSES[1]
 if hr==0x80:return CLASSES[2]
 return CLASSES[3] if hr&0x80000000 else CLASSES[4]
def integer(v):return type(v) is int

def analyze(doc,*,include_intervals=False):
 a=doc.get('Acquisition',{});mode=a.get('Mode');warnings=[]
 if mode=='off':return dict(mode=mode,status='disabled_no_acquisition_attribution',warnings=[],attempts=0)
 if mode!='boundary':raise ValueError('unknown/missing acquisition mode')
 rows=a.get('Rows') or [];counts=[[[0]*5 for _ in range(2)] for _ in range(2)]
 if not isinstance(rows,list) or len(rows)>32768:raise ValueError('acquisition row bound')
 if not integer(a.get('Started')) or a['Started']<a.get('Total',0):raise ValueError('attempt start/finish mismatch')
 if a.get('Total')!=len(rows)+a.get('Dropped',-1):raise ValueError('acquisition total/loss mismatch')
 for field in ('Dropped','SurfaceMisses','PendingConflicts','BoundaryMissing'):
  if not integer(a.get(field)) or a[field]<0:raise ValueError('missing acquisition quality counter '+field)
  if a[field]:warnings.append(field)
 seqs=[];usable={};timing={};bad_surfaces=set();last=0
 if a['Started']!=a['Total']:warnings.append('unfinished_attempts')
 if a.get('PendingConflicts'):rows=sorted(rows,key=lambda e:e.get('Seq',-1))
 for e in rows:
  for k in ('Seq','Host','Chain','Frame','Source','Generation','ArmGeneration','MediaUS','Surface','Role','Operation','Key','TimeoutMS','OuterEnter','NativeEnter','NativeReturn','OuterExit','NativeCalls','HRESULT','PriorOwnerRole','PriorAcquireSeq','PriorAcquiredAt','PriorReleaseSeq','PriorReleasedAt'):
   if not integer(e.get(k)) or e[k]<0:raise ValueError('invalid acquisition integer '+k)
  for k in ('MatchedSurface','Nested','LedgerKnown','LedgerConflict'):
   if type(e.get(k)) is not bool:raise ValueError('missing acquisition boolean '+k)
  if e['Seq']<=last:raise ValueError('duplicate/nonmonotonic acquisition sequence')
  last=e['Seq'];seqs.append(last)
  if e['Role'] not in (1,2) or e['Operation'] not in (8,9) or e['HRESULT']>0xffffffff:raise ValueError('invalid operation/role/HRESULT')
  c=hr_class(e['HRESULT'])
  if c!=e.get('Class'):raise ValueError('HRESULT classification mismatch')
  counts[e['Role']-1][0 if e['Operation']==8 else 1][CLASSES.index(c)]+=1
  boundary=e['NativeCalls']==1 and e['OuterEnter']<=e['NativeEnter']<=e['NativeReturn']<=e['OuterExit']
  matched=e['MatchedSurface'] and e['Surface']>0 and e['Generation']>0 and e['Source']>0 and e['Host']>0 and e['Key']==0 and (e.get('RequestedGeneration',0) in (0,e['Generation']))
  usable[e['Seq']]=bool(boundary and matched and not e['Nested'] and e['LedgerKnown'] and not e['LedgerConflict'])
  outer=e['OuterExit']-e['OuterEnter'];native=e['NativeReturn']-e['NativeEnter'] if boundary else None
  timing[e['Seq']]=dict(outer_ns=outer,native_boundary_ns=native,wrapper_ns=outer-native if boundary else None)
  if not boundary:warnings.append('invalid_native_boundary')
  if not matched:warnings.append('unmatched_surface_or_generation_or_key')
  if e['Nested'] or e['LedgerConflict']:bad_surfaces.add((e['Generation'],e['Surface']))
 if not a['Dropped'] and counts!=a.get('Counts'):raise ValueError('per-attempt HRESULT count mismatch')
 if a['Dropped']:warnings.append('counts_include_unstored_attempts')
 # Any loss/nesting/invalid boundary prevents timing/ownership attribution. Raw returns remain descriptive.
 global_ok=not any(k in warnings for k in ('Dropped','PendingConflicts','BoundaryMissing','invalid_native_boundary','unfinished_attempts'))
 holds=[];owners={};unmatched_release=0
 for e in rows:
  key=e['Generation'],e['Surface']
  if not usable[e['Seq']] or key in bad_surfaces:continue
  if e['Operation']==8:
   if e['HRESULT']==0:
    if key in owners:bad_surfaces.add(key);owners.pop(key,None)
    else:owners[key]=e
   elif e['HRESULT']!=0x102:owners.pop(key,None);bad_surfaces.add(key)
  else:
   first=owners.pop(key,None)
   if e['HRESULT']!=0:bad_surfaces.add(key);continue
   if first is None:unmatched_release+=1;continue
   if first['Role']!=e['Role'] or e['PriorAcquireSeq']!=first['Seq'] or first['Source']!=e['Source'] or first['OuterExit']>e['OuterEnter']:
    bad_surfaces.add(key);unmatched_release+=1;continue
   holds.append(dict(generation=key[0],surface=key[1],source=e['Source'],role=e['Role'],acquire_seq=first['Seq'],release_seq=e['Seq'],begin_ns=first['OuterExit'],end_ns=e['OuterEnter']))
 holds=[h for h in holds if (h['generation'],h['surface']) not in bad_surfaces] if global_ok else []
 observations=[];byseq={e['Seq']:e for e in rows}
 for e in rows:
  if e['Operation']!=8:continue
  t=timing[e['Seq']];key=e['Generation'],e['Surface'];overlaps=[]
  matched=global_ok and usable[e['Seq']] and key not in bad_surfaces
  if matched:
   for h in holds:
    if (h['generation'],h['surface'],h['source'])!=(e['Generation'],e['Surface'],e['Source']) or h['role']==e['Role']:continue
    n=max(0,min(e['NativeReturn'],h['end_ns'])-max(e['NativeEnter'],h['begin_ns']))
    if n:overlaps.append(dict(acquire_seq=h['acquire_seq'],release_seq=h['release_seq'],observed_cpu_hold_overlap_ns=n))
  c=e['Class']
  if global_ok and c=='WAIT_ABANDONED':label='abandoned_return_observed'
  elif global_ok and c=='WAIT_TIMEOUT':label='timeout_return_observed'
  elif not matched:label='ambiguous_or_unmatched_no_attribution'
  elif c=='WAIT_TIMEOUT':label='timeout_return_observed'
  elif c=='WAIT_ABANDONED':label='abandoned_return_observed'
  elif c!='S_OK':label='non_success_return_observed'
  elif t['outer_ns']>=10_000_000 and t['wrapper_ns']>t['native_boundary_ns']:label='outside_native_boundary_dominant'
  elif t['native_boundary_ns']>=10_000_000:label='native_boundary_delay_ambiguous'
  else:label='short_success'
  observations.append(dict(boundaries_ns=[e[k] for k in ('OuterEnter','NativeEnter','NativeReturn','OuterExit')],prior_owner_context={'role':e['PriorOwnerRole'],'acquire_seq':e['PriorAcquireSeq'],'acquired_ns':e['PriorAcquiredAt'],'matched_in_trace':e['PriorAcquireSeq'] in byseq,'context_only':True},seq=e['Seq'],generation=e['Generation'],surface=e['Surface'],source=e['Source'],role=e['Role'],hr=e['HRESULT'],hr_class=c,classification=label,**t,matched_cpu_holds=overlaps,
    surface_attribution=matched,scheduler_evidence=False,root_cause='unresolved'))
 # Fences/time/context match Submit intervals, not physical display or native kernel entries.
 samples=doc.get('Rows') or [];sample_times=[s['At'] for s in samples];intervals={};matched_events=set()
 if sample_times!=sorted(sample_times):raise ValueError('nonmonotonic submit times')
 for e in rows:
  idx=bisect.bisect_left(sample_times,e['OuterExit'])
  if idx<=0 or idx>=len(samples):continue
  old,new=samples[idx-1],samples[idx];d=new['Draw'];c=d.get('Comparison',{})
  if not(global_ok and usable[e['Seq']] and (e['Generation'],e['Surface']) not in bad_surfaces):continue
  if not(e['OuterEnter']>=old['At'] and e['OuterExit']<=new['At'] and old.get('AcquisitionSeq',-1)<e['Seq']<=new.get('AcquisitionSeq',-1) and e['Seq']<=d.get('AcquisitionSeq',-1)):continue
  if not(e['Host']==new['Host']==d['Host'] and e['Source']==d['Source'] and e['Generation']==c.get('NaturalGeneration') and e['ArmGeneration']==c.get('ArmGeneration')):continue
  if e['Role']==2 and (e['Chain']!=new['Chain'] or e['Frame']!=new['Frame']):continue
  k=old['Seq'],new['Seq'];v=intervals.setdefault(k,dict(submit_seq=list(k),attempts=0,acquires=0,releases=0,writer_native_ns=0,reader_native_ns=0,wrapper_ns=0))
  v['attempts']+=1;v['acquires' if e['Operation']==8 else 'releases']+=1
  if e['Operation']==8:v['writer_native_ns' if e['Role']==1 else 'reader_native_ns']+=timing[e['Seq']]['native_boundary_ns']
  v['wrapper_ns']+=timing[e['Seq']]['wrapper_ns'];matched_events.add(e['Seq'])
 # Do not turn an unmatched attempt into a zero native-call budget.
 for old,new in zip(samples,samples[1:]):
  k=old['Seq'],new['Seq'];lo,hi=old.get('AcquisitionSeq'),new.get('AcquisitionSeq')
  expected=hi-lo if integer(lo) and integer(hi) and hi>=lo else None
  v=intervals.setdefault(k,dict(submit_seq=list(k),attempts=0,acquires=0,releases=0,writer_native_ns=0,reader_native_ns=0,wrapper_ns=0))
  v['expected_attempts']=expected;v['complete']=bool(global_ok and expected is not None and expected==v['attempts'])
  v['status']='matched_complete' if v['complete'] else 'incomplete_no_budget_attribution'
  for field in ('writer_native_ns','reader_native_ns','wrapper_ns'):v['matched_'+field]=v.pop(field)
 classified=collections.Counter(x['classification'] for x in observations)
 # Bounded anonymous summary; no full attempt trace is exported by this analyzer.
 top=sorted(observations,key=lambda x:x['outer_ns'],reverse=True)[:20]
 duration_stats={}
 for role in (1,2):
  duration_stats[str(role)]={}
  for field in ('outer_ns','native_boundary_ns','wrapper_ns'):
   values=sorted(timing[e['Seq']][field] for e in rows if e['Role']==role and e['Operation']==8 and timing[e['Seq']][field] is not None)
   duration_stats[str(role)][field]=dict(n=len(values),sum=sum(values),p50=values[math.ceil(len(values)*.5)-1],p99=values[math.ceil(len(values)*.99)-1],max=values[-1]) if values else None
 return dict(duration_stats=duration_stats,interval_status_counts=dict(collections.Counter(x['status'] for x in intervals.values())),mode=mode,status='observed' if global_ok else 'ambiguous_trace_quality',warnings=sorted(set(warnings)),attempts=a['Total'],stored=len(rows),dropped=a['Dropped'],counts=a['Counts'],
   classifications=dict(classified),pointer_rebindings=a.get('PointerRebindings',0),matched_cpu_holds=len(holds),matched_hold_examples=holds[:20],unmatched_release_contexts=unmatched_release,open_cpu_holds=len(owners),surface_conflicts=len(bad_surfaces),
   matched_submit_attempts=len(matched_events),unmatched_submit_attempts=len(rows)-len(matched_events),top_acquires=top,submit_intervals=list(intervals.values()) if include_intervals else [],
   root_cause='unresolved',scheduler_evidence=False,meaning='native boundary includes syscall/runtime/driver wait and descheduling; CPU hold overlap is context, not causal wait duration')

def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('capture',type=Path);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
 try:
  result=analyze(json.loads(a.capture.read_bytes()))
  with a.output.open('x',encoding='utf-8') as f:json.dump(result,f,indent=2,allow_nan=False)
  print(json.dumps({k:result[k] for k in ('mode','status','attempts')}));return 0
 except (OSError,ValueError,KeyError,TypeError,IndexError) as e:p.exit(2,'Acquisition review stopped: '+str(e)+'\n')
if __name__=='__main__':raise SystemExit(main())
