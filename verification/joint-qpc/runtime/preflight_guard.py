"""Diagnostic preflight fixed deadlines. No media getters or display evidence."""
from dataclasses import dataclass
import json, math, os, signal, threading, time

@dataclass(frozen=True)
class Policy:
    startup: float=15.0
    preparation: float=120.0
    playback: float=20.0
    graceful: float=3.0
    reap: float=2.0
    interval: float=.025
    def __post_init__(self):
        if not all(math.isfinite(v) and v>0 for v in self.__dict__.values()):raise ValueError('positive finite policy required')

class Deadlines:
    def __init__(self,origin,p):
        self.origin=origin;self.p=p;self.start=None;self.marker=None;self.receipt_seen=False
        self.reason=None;self.stop_at=None;self.ready=False;self.expired=False;self.expired_reason=None;self.expiry=None;self.expired_at=None
    def request(self,reason,now):
        if self.reason is None:self.reason=reason;self.stop_at=now
    def tick(self,now):
        if self.expired:return
        if not self.receipt_seen and now>=self.origin+self.p.startup:reason='startup-deadline';end=self.origin+self.p.startup
        elif self.start is not None and now>=self.start+self.p.playback:reason='playback-deadline';end=self.start+self.p.playback
        elif self.start is None and now>=self.origin+self.p.preparation:reason='preparation-deadline';end=self.origin+self.p.preparation
        else:return
        self.expired=True;self.expired_reason=reason;self.expiry=end;self.expired_at=now;self.request(reason,now)
    def observe(self,g,ready,now):
        if g.get('Version')!=4:return
        self.receipt_seen=True;k=(g.get('ArmGeneration'),g.get('PlaybackStartedAt'))
        if all(type(v) is int and v>0 for v in k):
            if self.start is None:self.start=now;self.marker=k
            elif k!=self.marker:self.request('playback-context-changed',now)
        self.tick(now)
        if ready:self.ready=True;self.request('ready' if self.start is not None else 'ready-without-start',now)

class OwnedChild:
    def __init__(self,proc):
        self.proc=proc;self.fd=None
        if os.name=='nt':
            import ctypes
            from ctypes import wintypes as w
            k=ctypes.WinDLL('kernel32',use_last_error=True,winmode=0x800)
            k.GetProcessId.argtypes=[w.HANDLE];k.GetProcessId.restype=w.DWORD
            if k.GetProcessId(int(proc._handle))!=proc.pid:raise RuntimeError('owned process handle mismatch')
        elif hasattr(os,'pidfd_open') and hasattr(signal,'pidfd_send_signal'):self.fd=os.pidfd_open(proc.pid)
        else:raise RuntimeError('stable owned child handle unavailable')
    def poll(self):return self.proc.poll()
    def soft_close(self):
        if self.poll() is not None:return 0
        self.proc.stdin.write(b'MYGO_PREFLIGHT_STOP_V1\n');self.proc.stdin.flush();return 1
    def force(self):
        if self.poll() is not None:return False
        if os.name=='nt':self.proc.kill()
        else:signal.pidfd_send_signal(self.fd,signal.SIGKILL)
        return True
    def close(self):
        if self.fd is not None:os.close(self.fd);self.fd=None
        if self.proc.stdin is not None:self.proc.stdin.close()

class Supervisor:
    def __init__(self,policy=None,clock=time.monotonic):
        self.p=policy or Policy();self.clock=clock;self.state=Deadlines(clock(),self.p)
        self.lock=threading.Lock();self.changed=threading.Event();self.done=threading.Event();self.child=None;self.cancelled=False
        self.forced=False;self.confirmed=False;self.soft_requested=False;self.soft_done=False;self.soft_error=False;self.error=False
        self.code=None;self.force_at=None;self.exit_at=None;self.force_attempted=False;self.request_at=None;self.bind_at=None;self.close_count=None
        self.thread=threading.Thread(target=self._run,daemon=True);self.thread.start()
    def bind(self,child):
        with self.lock:
            if self.child is not None:raise RuntimeError('owned child cannot be rebound')
            self.child=child;self.bind_at=self.clock()
        self.changed.set()
    def observe(self,g,ready):
        with self.lock:self.state.observe(g,ready,self.clock())
        self.changed.set()
    def abort(self,reason='launcher-error'):
        with self.lock:self.state.request(reason,self.clock())
        self.changed.set()
    def _soft(self,child):
        try:self.close_count=child.soft_close()
        except (OSError,RuntimeError):self.soft_error=True
        finally:self.soft_done=True
    def _run(self):
        try:
            while True:
                now=self.clock()
                with self.lock:self.state.tick(now);child=self.child;reason=self.state.reason
                if self.cancelled and child is None:return
                if child is not None:
                    code=child.poll()
                    if code is not None:self.code=code;self.confirmed=True;self.exit_at=now;return
                    if reason:
                        if not self.soft_requested:
                            self.soft_requested=True;self.request_at=now
                            threading.Thread(target=self._soft,args=(child,),daemon=True).start()
                        if not self.force_attempted and now>=self.request_at+self.p.graceful:
                            self.force_attempted=True
                            try:self.forced=child.force()
                            except (OSError,RuntimeError):self.error=True
                            self.force_at=now
                        if self.force_at is not None and now>=self.force_at+self.p.reap:self.error=True;return
                self.changed.wait(self.p.interval);self.changed.clear()
        except BaseException:self.error=True
        finally:self.done.set()
    def cleanup(self):
        if self.child is None:self.cancelled=True;self.changed.set();self.done.wait(.1);return
        if not self.done.is_set():self.abort();self.done.wait(self.p.graceful+self.p.reap+1)
        if self.child.poll() is None:
            self.error=True
            try:self.forced=self.child.force() or self.forced
            except (OSError,RuntimeError):pass
            end=self.clock()+self.p.reap
            while self.clock()<end and self.child.poll() is None:time.sleep(self.p.interval)
            self.code=self.child.poll();self.confirmed=self.code is not None
        if not self.soft_requested or self.soft_done:self.child.close()
    def report(self):
        with self.lock:
            s=self.state
            rel=lambda v:None if v is None else v-s.origin
            return dict(Version=1,Policy=s.p.__dict__,Reason=s.reason or 'natural-exit',ReadyObserved=s.ready,DeadlineExpired=s.expired,DeadlineReason=s.expired_reason,
                NormalCloseRequested=self.soft_requested,NormalCloseDispatchCompleted=self.soft_done,NormalCloseError=self.soft_error,OwnedCloseMessages=self.close_count,
                ForceAttempted=self.force_attempted,Forced=self.forced,ShutdownConfirmed=self.confirmed,SupervisorError=self.error,PlaybackNotificationObserved=s.start is not None,
                PlaybackElapsed=None if self.exit_at is None or s.start is None else self.exit_at-s.start,StopDecisionElapsed=rel(s.stop_at),ProcessBoundElapsed=rel(self.bind_at),
                PlaybackNotificationElapsed=rel(s.start),DeadlineElapsed=rel(s.expiry),DeadlineDetectionElapsed=rel(s.expired_at),NormalCloseRequestElapsed=rel(self.request_at),ForceRequestElapsed=rel(self.force_at),ShutdownObservedElapsed=rel(self.exit_at))

def open_receipt(path):
    if os.name != 'nt':
        return path.open('rb')
    return _open_windows_receipt(path)


if os.name == 'nt':
    import ctypes
    import msvcrt
    from ctypes import wintypes as w

    _kernel32 = ctypes.WinDLL('kernel32', use_last_error=True, winmode=0x800)
    _create_file = _kernel32.CreateFileW
    _create_file.argtypes = [w.LPCWSTR, w.DWORD, w.DWORD, w.LPVOID, w.DWORD, w.DWORD, w.HANDLE]
    _create_file.restype = w.HANDLE
    _close_handle = _kernel32.CloseHandle
    _close_handle.argtypes = [w.HANDLE]
    _close_handle.restype = w.BOOL
    _INVALID_HANDLE = ctypes.c_void_p(-1).value
    _GENERIC_READ = 0x80000000
    _SHARE_READ_WRITE_DELETE = 0x7
    _OPEN_EXISTING = 3
    _FILE_ATTRIBUTE_NORMAL = 0x80

    def _open_windows_receipt(path):
        handle = _create_file(os.fspath(path), _GENERIC_READ, _SHARE_READ_WRITE_DELETE,
                              None, _OPEN_EXISTING, _FILE_ATTRIBUTE_NORMAL, None)
        if handle == _INVALID_HANDLE:
            raise ctypes.WinError(ctypes.get_last_error())
        try:
            fd = msvcrt.open_osfhandle(handle, os.O_RDONLY | os.O_BINARY | os.O_NOINHERIT)
        except BaseException:
            _close_handle(handle)
            raise
        try:
            return os.fdopen(fd, 'rb')
        except BaseException:
            os.close(fd)
            raise


class ReceiptReader:
    def __init__(self,path):
        self.path=path;self.value={};self.stop=threading.Event();self.errors=0
        self.thread=threading.Thread(target=self._run,daemon=True);self.thread.start()
    def _run(self):
        while not self.stop.is_set():
            try:
                with open_receipt(self.path) as f:data=f.read(262145)
                if len(data)>262144:raise ValueError('receipt too large')
                g=json.loads(data)
                if not isinstance(g,dict):raise ValueError('receipt type')
                self.value=g
            except (OSError,ValueError,UnicodeError):self.errors+=1
            self.stop.wait(.05)
    def close(self):self.stop.set();self.thread.join(timeout=.1)
