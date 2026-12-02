//go:build !windows
package naturalobs
func bridgePlatformStamp(bool)bridgeStamp{return bridgeStamp{}}
func bridgePlatformIdentity()bridgeIdentity{return bridgeIdentity{}}

func bridgePlatformQPC()(int64,bool){return 0,false}
