//go:build windows
package naturalobs
import("syscall";"unsafe")
var bridgeQPCProc=k32.NewProc("QueryPerformanceCounter")
var bridgeQPFProc=k32.NewProc("QueryPerformanceFrequency")
var bridgePIDProc=k32.NewProc("GetCurrentProcessId")
var bridgeProcessTimesProc=k32.NewProc("GetProcessTimes")
// UI-thread-only buffers; no heap allocation or per-attempt handle opening.
var bridgeTick int64
var bridgeFiles [4]syscall.Filetime
func bridgePlatformStamp(enter bool)bridgeStamp{
 var t uint32
 if enter {t=currentID()}
 ok,_,_:=syscall.SyscallN(bridgeQPCProc.Addr(),uintptr(unsafe.Pointer(&bridgeTick)))
 q:=bridgeTick
 if !enter {t=currentID()}
 return bridgeStamp{q,t,ok!=0&&t!=0}
}
func bridgePlatformIdentity()bridgeIdentity{
 var id bridgeIdentity
 pid,_,_:=syscall.SyscallN(bridgePIDProc.Addr());id.PID=uint32(pid);id.TID=currentID()
 ok,_,_:=syscall.SyscallN(bridgeQPFProc.Addr(),uintptr(unsafe.Pointer(&bridgeTick)));id.Frequency=bridgeTick
 if ok==0{return id}
 filetime:=func(proc uintptr,handle uintptr)(uint64,bool){
  r,_,_:=syscall.SyscallN(proc,handle,uintptr(unsafe.Pointer(&bridgeFiles[0])),uintptr(unsafe.Pointer(&bridgeFiles[1])),uintptr(unsafe.Pointer(&bridgeFiles[2])),uintptr(unsafe.Pointer(&bridgeFiles[3])))
  return uint64(bridgeFiles[0].HighDateTime)<<32|uint64(bridgeFiles[0].LowDateTime),r!=0
 }
 pc,pok:=filetime(bridgeProcessTimesProc.Addr(),^uintptr(0)) // current process (-1)
 tc,tok:=filetime(procThreadTimes.Addr(),^uintptr(1)) // current thread (-2)
 id.ProcessCreated,id.ThreadCreated,id.OK=pc,tc,pok&&tok&&id.PID!=0&&id.TID!=0&&id.Frequency>0
 return id
}

func bridgePlatformQPC()(int64,bool){ok,_,_:=syscall.SyscallN(bridgeQPCProc.Addr(),uintptr(unsafe.Pointer(&bridgeTick)));return bridgeTick,ok!=0}
