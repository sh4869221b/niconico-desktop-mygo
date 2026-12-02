//go:build !windows

package naturalobs

import "os"

func replaceReadiness(from, to string) error { return os.Rename(from, to) }
