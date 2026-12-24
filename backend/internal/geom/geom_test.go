package geom

import (
	"math"
	"testing"
)

func circle(c Pt, r float64) []Seg {
	var out []Seg
	const n = 64
	at := func(i int) Pt {
		a := 2 * math.Pi * float64(i%n) / n
		return Pt{c.X + r*math.Cos(a), c.Y + r*math.Sin(a)}
	}
	for i := 0; i < n; i++ {
		out = append(out, Seg{at(i), at(i + 1)})
	}
	return out
}

func rect(x0, y0, x1, y1 float64) []Seg { return Rect{Pt{x0, y0}, Pt{x1, y1}}.Segs() }

func TestOverlapArea(t *testing.T) {
	quad := RotRect(Pt{0, 0}, 10, 2, 45)
	turned := []Seg{{quad[0], quad[1]}, {quad[1], quad[2]}, {quad[2], quad[3]}, {quad[3], quad[0]}}
	ell := []Seg{{Pt{0, 0}, Pt{4, 0}}, {Pt{4, 0}, Pt{4, 1}}, {Pt{4, 1}, Pt{1, 1}}, {Pt{1, 1}, Pt{1, 4}}, {Pt{1, 4}, Pt{0, 4}}, {Pt{0, 4}, Pt{0, 0}}}
	for name, c := range map[string]struct {
		a, b []Seg
		want float64
	}{
		"rectangles":               {rect(0, 0, 4, 4), rect(3, 2, 8, 8), 2},
		"apart":                    {rect(0, 0, 1, 1), rect(2, 2, 3, 3), 0},
		"inside":                   {circle(Pt{0, 0}, 5), rect(-1, -1, 1, 1), 4},
		"corner of a circle's box": {circle(Pt{0, 0}, 5), rect(4, 4, 6, 6), 0},
		"notch of an L":            {ell, rect(2, 2, 4, 4), 0},
		"box of a turned part":     {turned, rect(2, 2, 4, 4), 0},
	} {
		if got, _ := OverlapArea(c.a, c.b); math.Abs(got-c.want) > 0.02 {
			t.Errorf("%s: %.3f, want %.3f", name, got, c.want)
		}
	}
	if _, at := OverlapArea(rect(0, 0, 4, 4), rect(3, 2, 8, 8)); !at.Near(Pt{3.5, 3}, 0.02) {
		t.Errorf("centroid %v", at)
	}
	if !Closed(ell, 0.01) || Closed(ell[1:], 0.01) || Closed(nil, 0.01) {
		t.Error("Closed")
	}
}
