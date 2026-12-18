package rfx

import "testing"

func TestSampleFrame(t *testing.T) {
	ctx := NewContext()
	if _, err := ParseRFXMessage(sampleHeader, ctx); err != nil {
		t.Fatalf("header: %v", err)
	}
	frame, err := ParseRFXMessage(sampleData, ctx)
	if err != nil {
		t.Fatalf("frame: %v", err)
	}
	if len(frame.Tiles) != 1 {
		t.Fatalf("%d tiles", len(frame.Tiles))
	}
	tile := frame.Tiles[0]
	bad := 0
	for i, want := range samplePicture {
		r, g, b := byte(want>>16), byte(want>>8), byte(want)
		px := tile.RGBA[i*4 : i*4+3]
		if diff(px[0], r) > 1 || diff(px[1], g) > 1 || diff(px[2], b) > 1 {
			if bad < 5 {
				t.Errorf("pixel %d,%d: %v, want %d %d %d", i%64, i/64, px, r, g, b)
			}
			bad++
		}
	}
	if bad > 0 {
		t.Errorf("%d of 4096 pixels off", bad)
	}
}

func diff(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
