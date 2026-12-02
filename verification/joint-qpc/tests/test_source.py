import ast,hashlib,json,os,signal,subprocess,sys,tempfile,threading,unittest
from pathlib import Path
from unittest.mock import patch
TESTS=Path(__file__).resolve().parent;RUNTIME=TESTS.parent/'runtime';REPO=TESTS.parents[2]
sys.path[:0]=[str(RUNTIME),str(TESTS)]
import preflight
from preflight_guard import Policy,Deadlines,Supervisor,OwnedChild
from bridge_tools import read_bracket
from contracts import PARSER_SHA256,PREFLIGHT_AST_SHA256
P=Policy(.4,.7,.25,.12,.25,.005)
def packet(ready=False,stamp=1):return dict(Version=4,Armed=True,ArmValid=True,ArmGeneration=1,PlaybackStartedAt=stamp,Ready=ready)
class SourceContract(unittest.TestCase):
 def test_parsers_and_long_launcher_unchanged(self):
  for name, expected in PARSER_SHA256.items():
   # Git may check out CRLF on Windows. Compare the canonical LF source.
   source = (RUNTIME / name).read_bytes().replace(b"\r\n", b"\n")
   self.assertEqual(hashlib.sha256(source).hexdigest(), expected, name)
 def test_acceptance_ast_unchanged(self):
  t=ast.parse((RUNTIME/'preflight.py').read_text())
  for n,h in PREFLIGHT_AST_SHA256.items():
   node=next(x for x in t.body if isinstance(x,(ast.FunctionDef,ast.ClassDef)) and x.name==n)
   self.assertEqual(hashlib.sha256(ast.dump(node,include_attributes=False).encode()).hexdigest(),h,n)
 def test_100us_inclusive_and_138point8_rejection(self):
  self.assertEqual(read_bracket(100,1100,True,10000000,0,2000,'synthetic'),100000)
  for end in [1101,1488]:
   with self.assertRaisesRegex(ValueError,'unchanged 100us'):read_bracket(100,end,True,10000000,0,2000,'synthetic')
 def test_new_seek_retry_instrumented_at_actual_api_route(self):
  s=(REPO/'dependencies/mygo/ui/video/mf_windows.go').read_text();a=s.index('func (e *mfEngine) seek(');b=s.index('func (e *mfEngine) seekAt(');end=s.index('func (e *mfEngine) SetLoop(')
  self.assertNotIn('NaturalSeek',s[a:b]);self.assertEqual(s[b:end].count('naturalobs.NaturalSeek(e.naturalGeneration,2)'),1)
  self.assertLess(s[b:end].index('NaturalSeek'),s[b:end].index('engineSetCurrentTime'))
class DeadlinesTest(unittest.TestCase):
 def test_fixed_previous_policy(self):self.assertEqual(Policy(),Policy(15,120,20,3,2,.025))
 def test_startup_and_preparation(self):
  d=Deadlines(0,Policy());d.tick(15);self.assertEqual(d.reason,'startup-deadline')
  d=Deadlines(0,Policy());d.observe({'Version':4},False,1);d.observe({'Version':4},False,119);d.tick(120);self.assertEqual(d.reason,'preparation-deadline')
 def test_ready_never_cancels_deadline(self):
  for ready in [False,True]:
   d=Deadlines(0,Policy());d.observe(packet(),False,1);d.observe(packet(ready),ready,20.9);d.tick(21);self.assertEqual(d.expiry,21)
 def test_late_ready_rejected(self):
  d=Deadlines(0,Policy());d.observe(packet(),False,1);d.observe(packet(True),True,22);self.assertEqual(d.reason,'playback-deadline')
 def test_receipt_loss_change_cannot_extend(self):
  d=Deadlines(0,Policy());d.observe(packet(),False,1);d.observe({},False,2);d.observe(packet(stamp=2),False,3);self.assertEqual(d.start,1);self.assertEqual(d.reason,'playback-context-changed');d.tick(21);self.assertTrue(d.expired)
 def test_late_creation_still_expired(self):
  d=Deadlines(0,Policy());d.tick(16);d.observe(packet(True),True,17);self.assertEqual(d.reason,'startup-deadline')
 def test_incomplete_or_forced_rejected(self):
  good={'exit':0,'timed_out':False,'Guard':dict(Version=1,ShutdownConfirmed=True,ReadyObserved=True,PlaybackNotificationObserved=True,Forced=False,DeadlineExpired=False,SupervisorError=False,Reason='ready')}
  self.assertTrue(preflight.guard_acceptable(good))
  for k in ['Forced','DeadlineExpired','SupervisorError']:
   x=json.loads(json.dumps(good));x['Guard'][k]=True;self.assertFalse(preflight.guard_acceptable(x))
  self.assertFalse(preflight.guard_acceptable({'exit':0}))
class MockOwner:
 def __init__(self,exited=False,soft_exit=False):self.code=0 if exited else None;self.soft_exit=soft_exit;self.soft=0;self.kills=0;self.closed=False
 def poll(self):return self.code
 def soft_close(self):
  if self.code is None:self.soft+=1
  if self.soft_exit:self.code=0
 def force(self):
  if self.code is not None:return False
  self.kills+=1;self.code=-9;return True
 def close(self):self.closed=True
class SupervisorTest(unittest.TestCase):
 def test_natural_exit_race(self):
  c=MockOwner(True);s=Supervisor(P);s.bind(c);self.assertTrue(s.done.wait(2));s.cleanup();self.assertEqual((c.soft,c.kills),(0,0))
 def test_ready_and_ignored_close(self):
  for accept in [False,True]:
   c=MockOwner(soft_exit=accept);s=Supervisor(P);s.bind(c);s.observe(packet(accept),accept);self.assertTrue(s.done.wait(2));s.cleanup();self.assertEqual(c.kills,0 if accept else 1)
 def test_blocked_soft_cannot_block_force(self):
  release=threading.Event()
  class C(MockOwner):
   def soft_close(self):release.wait(2)
  c=C();s=Supervisor(P);s.bind(c);s.abort();self.assertTrue(s.done.wait(2));s.cleanup();self.assertEqual(c.kills,1);self.assertFalse(c.closed);release.set()
 def test_force_failure_unknown_bounded(self):
  class C(MockOwner):
   def force(self):raise OSError('synthetic')
  c=C();s=Supervisor(P);s.bind(c);s.abort();self.assertTrue(s.done.wait(2));s.cleanup();self.assertFalse(s.confirmed);self.assertTrue(s.error)
 def test_creation_cancellation(self):
  s=Supervisor(P);s.cleanup();self.assertTrue(s.done.wait(1))
@unittest.skipUnless(os.name=='posix' and hasattr(os,'pidfd_open') and hasattr(signal,'pidfd_send_signal'),'Linux-only harmless child fixture')
class RealEntry(unittest.TestCase):
 def entry(self,mode,policy=P):
  children=[];owners=[]
  with tempfile.TemporaryDirectory() as td:
   root=Path(td);bundle=root/'bundle';bundle.mkdir();profile=root/'profile';profile.mkdir();(profile/'roaming').mkdir();(profile/'local').mkdir();out=root/'one'
   # Text sentinel, not a PE/executable payload; genuine manifest verification
   # runs on this test bundle. Only the fixed spawn is substituted in-process.
   (bundle/'MyGoComparison.exe').write_text('self-generated test sentinel, never executed')
   for n in ['compare.py','analyze.py']:(bundle/n).write_bytes((RUNTIME/n).read_bytes())
   (bundle/'SHA256SUMS').write_text(''.join(hashlib.sha256(p.read_bytes()).hexdigest()+'  '+p.name+'\n' for p in sorted(bundle.iterdir())))
   def spawn(args,**kw):
    self.assertEqual(kw['stdin'],subprocess.PIPE);self.assertEqual(kw['env']['MYGO_PREFLIGHT_CONTROL'],'stdin-v1')
    c=subprocess.Popen([sys.executable,str(TESTS/'synthetic_child.py'),mode],cwd=kw['cwd'],env=kw['env'],stdin=kw['stdin'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL);children.append(c);return c
   def own(c):o=OwnedChild(c);owners.append(o);return o
   argv=['preflight.py','run','A1','--folder',str(out),'--existing-profile',str(profile),'--clock-mode','qpc','--joint-series','on']
   try:
    with patch.object(preflight,'ROOT',bundle),patch.object(preflight,'runtime_services',return_value=(spawn,own,policy)),patch.object(sys,'argv',argv),patch.dict(os.environ,{},clear=True):
     with self.assertRaises(SystemExit) as e:preflight.main()
    self.assertEqual(e.exception.code,2);m=json.loads((out/'completed.json').read_text());self.assertTrue(m['Guard']['ShutdownConfirmed']);self.assertTrue(all(c.poll() is not None for c in children));return m
   finally:
    for o in owners:
     if o.poll() is None:o.force();o.proc.wait(timeout=2)
 def test_ready_closes_and_incomplete_rejected(self):self.assertFalse(self.entry('ready')['Guard']['Forced'])
 def test_frozen_stops(self):self.assertEqual(self.entry('frozen')['Guard']['DeadlineReason'],'playback-deadline')
 def test_startup_and_preparation_stops(self):
  self.assertEqual(self.entry('no-receipt')['Guard']['DeadlineReason'],'startup-deadline');self.assertEqual(self.entry('preparing')['Guard']['DeadlineReason'],'preparation-deadline')
 def test_ignored_close_only_owns_one_child(self):
  c=subprocess.Popen([sys.executable,'-c','import time;time.sleep(30)'],stdin=subprocess.PIPE);owner=OwnedChild(c)
  try:self.assertTrue(self.entry('ignore-close')['Guard']['Forced']);self.assertIsNone(c.poll())
  finally:owner.force();c.wait(timeout=2);owner.close()
 def test_normal_exit_race(self):self.assertFalse(self.entry('exit-race')['Guard']['Forced'])
 def test_production_20_seconds(self):
  g=self.entry('frozen',Policy())['Guard'];self.assertGreaterEqual(g['NormalCloseRequestElapsed']-g['PlaybackNotificationElapsed'],20);self.assertFalse(g['Forced'])
if __name__=='__main__':unittest.main()
