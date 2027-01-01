package preview

import (
	"image/color"
	"math"
	"testing"
)

func TestClampByteAndExtendedSGR(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   int
		want uint8
	}{
		{math.MinInt, 0},
		{-1000, 0},
		{-1, 0},
		{0, 0},
		{1, 1},
		{127, 127},
		{255, 255},
		{256, 255},
		{math.MaxUint32, 255},
		{math.MaxInt, 255},
	}
	for _, tc := range cases {
		if got := clampByte(tc.in); got != tc.want {
			t.Fatalf("clampByte(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}

	var st sgrState
	st.apply("38;2;-5;128;999999")
	want := color.RGBA{R: 0, G: 128, B: 255, A: 255}
	if st.fg != want {
		t.Fatalf("sgr truecolor fg = %#v, want %#v", st.fg, want)
	}
}
