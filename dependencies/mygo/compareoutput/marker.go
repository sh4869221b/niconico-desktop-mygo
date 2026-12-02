package compareoutput

// Decode checks both complementary rows of the fixed HLS fixture.
func Decode(low, high []byte) (int, bool) {
	const rowBytes = 960 * 4
	if len(low) < rowBytes || len(high) < rowBytes {
		return 0, false
	}
	var id int
	for col := range 16 {
		a, okA := markerCell(low, col)
		b, okB := markerCell(high, col)
		if !okA || !okB {
			return 0, false
		}
		switch col {
		case 0, 15:
			if !a || !b {
				return 0, false
			}
		case 1:
			if a || b {
				return 0, false
			}
		default:
			if a == b {
				return 0, false
			}
			if a {
				id |= 1 << (col - 2)
			}
		}
	}
	return id, id < 1800
}

func markerCell(row []byte, col int) (white, ok bool) {
	p := (col*60 + 30) * 4
	avg := (int(row[p]) + int(row[p+1]) + int(row[p+2])) / 3
	return avg >= 192, avg <= 63 || avg >= 192
}
