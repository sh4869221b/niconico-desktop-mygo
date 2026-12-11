//go:build !windows || (!amd64 && !arm64)

package ui

func CanMeasureSystemTextApart() bool { return false }

func MeasureSystemTextApart() (func(string, Font, float32, bool) (float32, float32), func()) {
	return nil, nil
}
