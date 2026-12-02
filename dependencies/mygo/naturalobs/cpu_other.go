//go:build !windows
package naturalobs
func currentID()uint32{return 1}
func threadTime()(int64,int64){return -1,-1}
