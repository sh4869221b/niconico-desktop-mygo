package compareoutput

import "testing"

func strips(id int) ([]byte, []byte) {
	low, high := make([]byte, 960*4), make([]byte, 960*4)
	for col := range 16 {
		p := (col*60 + 30) * 4
		a, b := byte(0), byte(0)
		switch col {
		case 0, 15:
			a, b = 235, 235
		case 1:
		default:
			if id&(1<<(col-2)) != 0 {
				a = 235
			} else {
				b = 235
			}
		}
		for j := range 3 {
			low[p+j], high[p+j] = a, b
		}
	}
	return low, high
}

func TestDecodeFixedHLSMarkers(t *testing.T) {
	for id := range 1800 {
		low, high := strips(id)
		if got, ok := Decode(low, high); !ok || got != id {
			t.Fatalf("marker %d decoded as %d, %t", id, got, ok)
		}
	}
}

func TestDecodeRejectsBrokenComplementAndGuard(t *testing.T) {
	low, high := strips(599)
	p := (60*2 + 30) * 4
	copy(low[p:p+3], high[p:p+3])
	if _, ok := Decode(low, high); ok {
		t.Fatal("corrupt complement was accepted")
	}
	low, high = strips(0)
	p = 30 * 4
	clear(low[p : p+3])
	if _, ok := Decode(low, high); ok {
		t.Fatal("corrupt guard was accepted")
	}
}
