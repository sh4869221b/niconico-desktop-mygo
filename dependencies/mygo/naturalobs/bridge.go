package naturalobs

import (
 "crypto/rand"
 "encoding/hex"
 "errors"
 "os"
 "runtime"
)

// Bridge is separate from acquisition mode: off preserves the acq1 native path.
// Local-only IDs are omitted by the anonymous Python summary.
type BridgeClock struct {
 BeforeNS int64 `json:",string"`
 QPC int64 `json:",string"`
 AfterNS int64 `json:",string"`
}
type BridgeRead struct {
 QPCBefore int64 `json:",string"`
 GoNS int64 `json:",string"`
 QPCAfter int64 `json:",string"`
 OK bool
}
type BridgeReport struct {
 Method,Runtime,GOOS,GOARCH,GoClockKind string
 BeginRead,EndRead BridgeRead
 ReadFailures int64
 Mode string
 Nonce string
 PID,TID uint32
 ProcessCreated uint64 `json:",string"`
 ThreadCreated uint64 `json:",string"`
 Frequency int64 `json:",string"`
 EndFrequency int64 `json:",string"`
 Begin,End BridgeClock
 Bound bool
 Invalid int64
 Attempts int64
 Failures int64
 Scope string
}
type bridgeIdentity struct {PID,TID uint32;ProcessCreated,ThreadCreated uint64;Frequency int64;OK bool}
type bridgeStamp struct {QPC int64;TID uint32;OK bool}
// Replaced only by package tests; no allocation, I/O, or dynamic configuration per call.
var bridgeIdentityRead=bridgePlatformIdentity
var bridgeStampRead=bridgePlatformStamp
var bridgeQPCRead=bridgePlatformQPC
func bridgeRead(s *session)BridgeRead {a,ok1:=bridgeQPCRead();g:=s.now();z,ok2:=bridgeQPCRead();return BridgeRead{a,g,z,ok1&&ok2&&a>0&&z>=a}}
func bridgeBeforeGo(e *AcquisitionEvent){e.GoEnterBeforeQPC,e.GoEnterOK=bridgeQPCRead()}
func bridgeAfterGo(e *AcquisitionEvent){e.GoReturnAfterQPC,e.GoReturnOK=bridgeQPCRead()}
func usesNativeQPC(mode string) bool { return mode == "qpc" || mode == "qpc-native" }

func bridgeConfigure(s *session)error{
 mode:=os.Getenv("MYGO_ACQUIRE_CLOCK")
 if mode==""||mode=="off"{return nil}
 if !usesNativeQPC(mode)||s.acquisition==nil{return errors.New("QPC bridge requires boundary acquisition mode")}
 var nonce [16]byte
 if _,err:=rand.Read(nonce[:]);err!=nil{return err}
 s.acquisition.Report.Bridge=BridgeReport{Method:"qpc-go-qpc-v3",Runtime:runtime.Version(),GOOS:runtime.GOOS,GOARCH:runtime.GOARCH,GoClockKind:"platform runtime monotonic; see exact toolchain audit",Mode:mode,Nonce:hex.EncodeToString(nonce[:]),Scope:"direct user-space native-call bracket; not kernel entry/exit or scheduler evidence"}
 if mode=="qpc-native" { s.acquisition.Report.Bridge.Method="native-qpc-v1" }
 return nil
}
func bridgeBind(s *session){
 if s.acquisition==nil||!usesNativeQPC(s.acquisition.Report.Bridge.Mode){return}
 b:=&s.acquisition.Report.Bridge
 before:=s.now();id:=bridgeIdentityRead();stamp:=bridgeStampRead(true);after:=s.now()
 if b.Bound {b.Invalid++;return} // never silently rebind a lifetime
 b.PID,b.TID,b.ProcessCreated,b.ThreadCreated,b.Frequency=id.PID,id.TID,id.ProcessCreated,id.ThreadCreated,id.Frequency
 b.Begin=BridgeClock{before,stamp.QPC,after};if b.Mode=="qpc" {b.BeginRead=bridgeRead(s)};b.Bound=true
 if runtime.GOOS=="windows"&&runtime.GOARCH=="amd64"&&runtime.Version()=="go1.27.3"{b.GoClockKind="KUSER_SHARED_DATA.InterruptTime * 100; tick-updated, not QPC"}
 if !id.OK||!stamp.OK||id.PID==0||id.TID==0||id.TID!=s.thread||stamp.TID!=id.TID||id.ProcessCreated==0||id.ThreadCreated==0||id.Frequency<=0||stamp.QPC<=0 {b.Invalid++}
}
func bridgeEnter(s *session,e *AcquisitionEvent){
 if !usesNativeQPC(s.acquisition.Report.Bridge.Mode){return}
 stamp:=bridgeStampRead(true);e.QPCEnter,e.TIDEnter,e.QPCEnterOK=stamp.QPC,stamp.TID,stamp.OK
}
func bridgeReturn(s *session,e *AcquisitionEvent){
 if !usesNativeQPC(s.acquisition.Report.Bridge.Mode){return}
 stamp:=bridgeStampRead(false);e.QPCReturn,e.TIDReturn,e.QPCReturnOK=stamp.QPC,stamp.TID,stamp.OK
}
func bridgeCheck(b *BridgeReport,e *AcquisitionEvent){
 if !usesNativeQPC(b.Mode){return};b.Attempts++
 e.BridgeValid=b.Bound&&b.Invalid==0&&e.NativeCalls==1&&e.QPCEnterOK&&e.QPCReturnOK&&e.QPCEnter>0&&e.QPCReturn>=e.QPCEnter&&e.TIDEnter==b.TID&&e.TIDReturn==b.TID
 if !e.BridgeValid {b.Failures++}
 if b.Method=="qpc-go-qpc-v3"&&(!e.GoEnterOK||!e.GoReturnOK||e.GoEnterBeforeQPC<=0||e.GoEnterBeforeQPC>e.QPCEnter||e.GoReturnAfterQPC<e.QPCReturn){b.ReadFailures++}
}
func bridgeFinish(s *session){
 if s.acquisition==nil||!usesNativeQPC(s.acquisition.Report.Bridge.Mode){return};b:=&s.acquisition.Report.Bridge
 before:=s.now();stamp:=bridgeStampRead(false);id:=bridgeIdentityRead();after:=s.now()
 b.End=BridgeClock{before,stamp.QPC,after};if b.Mode=="qpc" {b.EndRead=bridgeRead(s)};b.EndFrequency=id.Frequency
 if !id.OK||!stamp.OK||!b.Bound||id.PID!=b.PID||id.TID!=b.TID||stamp.TID!=b.TID||id.ProcessCreated!=b.ProcessCreated||id.ThreadCreated!=b.ThreadCreated||id.Frequency!=b.Frequency||stamp.QPC<b.Begin.QPC {b.Invalid++}
}
