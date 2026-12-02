"""Validate bounded natural-start provenance; zero clock labels are insufficient."""
def problems(n,host=None,source=None,chain=None):
 out=[]
 if not all(n.get(k) for k in ('High','Candidate','Verified','Anchor')) or n.get('Generation',0)<=0 or n.get('Invalid'):out.append('natural High start not verified')
 if any(n.get(k,-1)!=0 for k in ('AppSeeks','SeekRequests','APISeeks','ImplicitSeeks')):out.append('seek observed on selected generation')
 if n.get('PrepareCalls',0)<1 or n.get('PrepareTargetUS')!=0:out.append('nonzero/unknown source initial target')
 if not (0<=n.get('FirstPTS',-1)<=20_000_000 and n.get('LastPTS',-1)>n.get('FirstPTS',-1) and n.get('Publications',0)>=2):out.append('missing near-zero published progression')
 if not (0<=n.get('FirstMediaUS',-1)<=2_000_000 and n.get('LastMediaUS',-1)>n.get('FirstMediaUS',-1) and n.get('ConfirmedSamples',0)>=2):out.append('missing confirmed natural clock progression')
 if not (0<=n.get('FirstPresentedPTS',-1)<=20_000_000 and n.get('LastPresentedPTS',-1)>n.get('FirstPresentedPTS',-1) and n.get('Presented',0)>=2):out.append('missing near-zero presented progression')
 if host is not None and n.get('Host')!=host:out.append('natural host mismatch')
 if source is not None and n.get('Source')!=source:out.append('natural source mismatch')
 evidence=n.get('Evidence') or []
 if len(evidence)<2:out.append('missing presentation provenance endpoints')
 previous=None
 for e in evidence:
  if (e.get('Generation')!=n.get('Generation') or e.get('Host')!=n.get('Host') or (chain is not None and e.get('Chain')!=chain)
      or min(e.get(k,0) for k in ('Chain','Frame','Serial','Surface','SubmissionID','ShownID','ObservedID','QPC','Hz'))<=0
      or e.get('SubmissionID')!=e.get('ShownID') or e.get('ObservedID',0)<e.get('ShownID',0)):out.append('invalid displayed surface/publication association')
  if previous and (e.get('ShownID',0)<=previous.get('ShownID',0) or e.get('Serial',0)<=previous.get('Serial',0) or e.get('Frame',0)<=previous.get('Frame',0) or e.get('PTS',-1)<=previous.get('PTS',-1) or e.get('QPC',0)<=previous.get('QPC',0) or e.get('Hz')!=previous.get('Hz')):out.append('nonprogressing natural presentation endpoints')
  previous=e
 return sorted(set(out))
