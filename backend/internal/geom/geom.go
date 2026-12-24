// Package geom has the small 2D geometry kit used by the parsers and simulators (mm units).
package geom

import (
	"math"
	"sort"
)

type Pt struct{ X, Y float64 }

func (a Pt) Add(b Pt) Pt               { return Pt{a.X + b.X, a.Y + b.Y} }
func (a Pt) Sub(b Pt) Pt               { return Pt{a.X - b.X, a.Y - b.Y} }
func (a Pt) Mul(k float64) Pt          { return Pt{a.X * k, a.Y * k} }
func (a Pt) Dot(b Pt) float64          { return a.X*b.X + a.Y*b.Y }
func (a Pt) Dist(b Pt) float64         { return math.Hypot(a.X-b.X, a.Y-b.Y) }
func (a Pt) Near(b Pt, e float64) bool { return a.Dist(b) <= e }

type Seg struct{ A, B Pt }

func (s Seg) Len() float64 { return s.A.Dist(s.B) }

// DistPt returns distance from p to segment s.
func (s Seg) DistPt(p Pt) float64 {
	d := s.B.Sub(s.A)
	l2 := d.Dot(d)
	if l2 == 0 {
		return p.Dist(s.A)
	}
	t := math.Max(0, math.Min(1, p.Sub(s.A).Dot(d)/l2))
	return p.Dist(s.A.Add(d.Mul(t)))
}

// SegDist returns the minimum distance between two segments.
func SegDist(a, b Seg) float64 {
	if segIntersect(a, b) {
		return 0
	}
	return math.Min(math.Min(a.DistPt(b.A), a.DistPt(b.B)), math.Min(b.DistPt(a.A), b.DistPt(a.B)))
}

func cross(o, a, b Pt) float64 { return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X) }

func segIntersect(a, b Seg) bool {
	d1, d2 := cross(b.A, b.B, a.A), cross(b.A, b.B, a.B)
	d3, d4 := cross(a.A, a.B, b.A), cross(a.A, a.B, b.B)
	return ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))
}

type Rect struct{ Min, Max Pt }

func EmptyRect() Rect {
	return Rect{Pt{math.Inf(1), math.Inf(1)}, Pt{math.Inf(-1), math.Inf(-1)}}
}
func (r Rect) Empty() bool { return r.Min.X > r.Max.X || r.Min.Y > r.Max.Y }
func (r Rect) Add(p Pt) Rect {
	return Rect{Pt{math.Min(r.Min.X, p.X), math.Min(r.Min.Y, p.Y)}, Pt{math.Max(r.Max.X, p.X), math.Max(r.Max.Y, p.Y)}}
}
func (r Rect) Union(o Rect) Rect {
	if o.Empty() {
		return r
	}
	return r.Add(o.Min).Add(o.Max)
}
func (r Rect) Grow(d float64) Rect {
	return Rect{Pt{r.Min.X - d, r.Min.Y - d}, Pt{r.Max.X + d, r.Max.Y + d}}
}
func (r Rect) W() float64    { return r.Max.X - r.Min.X }
func (r Rect) H() float64    { return r.Max.Y - r.Min.Y }
func (r Rect) Area() float64 { return math.Max(0, r.W()) * math.Max(0, r.H()) }
func (r Rect) Center() Pt    { return Pt{(r.Min.X + r.Max.X) / 2, (r.Min.Y + r.Max.Y) / 2} }
func (r Rect) Contains(p Pt) bool {
	return p.X >= r.Min.X && p.X <= r.Max.X && p.Y >= r.Min.Y && p.Y <= r.Max.Y
}
func (r Rect) Overlaps(o Rect) bool {
	return r.Min.X < o.Max.X && o.Min.X < r.Max.X && r.Min.Y < o.Max.Y && o.Min.Y < r.Max.Y
}
func (r Rect) Intersect(o Rect) Rect {
	return Rect{Pt{math.Max(r.Min.X, o.Min.X), math.Max(r.Min.Y, o.Min.Y)}, Pt{math.Min(r.Max.X, o.Max.X), math.Min(r.Max.Y, o.Max.Y)}}
}

// Segs returns the four sides.
func (r Rect) Segs() []Seg {
	b, d := Pt{r.Max.X, r.Min.Y}, Pt{r.Min.X, r.Max.Y}
	return []Seg{{r.Min, b}, {b, r.Max}, {r.Max, d}, {d, r.Min}}
}

// Closed reports whether every segment end meets another segment's end within tol.
func Closed(segs []Seg, tol float64) bool {
	for i, s := range segs {
		for _, p := range [2]Pt{s.A, s.B} {
			met := false
			for j, o := range segs {
				if i != j && (o.A.Near(p, tol) || o.B.Near(p, tol)) {
					met = true
					break
				}
			}
			if !met {
				return false
			}
		}
	}
	return len(segs) > 0
}

// OverlapArea returns the area two closed outlines share and its centroid. The outlines may be concave
// and their segments in any order. It adds up thin horizontal strips.
func OverlapArea(a, b []Seg) (float64, Pt) {
	ra, rb := segBounds(a), segBounds(b)
	if ra.Empty() || rb.Empty() || !ra.Overlaps(rb) {
		return 0, Pt{}
	}
	a, b = uniqueSegs(a), uniqueSegs(b)
	box := ra.Intersect(rb)
	n := int(math.Min(2000, math.Ceil(box.H()/0.01)))
	dy := box.H() / float64(n)
	var area, mx, my float64
	for k := 0; k < n; k++ {
		y := box.Min.Y + (float64(k)+0.5)*dy
		xa, xb := crossings(a, y), crossings(b, y)
		for i := 0; i+1 < len(xa); i += 2 {
			for j := 0; j+1 < len(xb); j += 2 {
				lo, hi := math.Max(xa[i], xb[j]), math.Min(xa[i+1], xb[j+1])
				if hi > lo {
					d := (hi - lo) * dy
					area += d
					mx += d * (lo + hi) / 2
					my += d * y
				}
			}
		}
	}
	if area == 0 {
		return 0, Pt{}
	}
	return area, Pt{mx / area, my / area}
}

// uniqueSegs drops empty segments and repeats: an outline drawn twice would otherwise cancel itself out.
func uniqueSegs(segs []Seg) []Seg {
	const tol = 1e-3
	var out []Seg
next:
	for _, s := range segs {
		if s.A.Near(s.B, 1e-9) {
			continue
		}
		for _, o := range out {
			if o.A.Near(s.A, tol) && o.B.Near(s.B, tol) || o.A.Near(s.B, tol) && o.B.Near(s.A, tol) {
				continue next
			}
		}
		out = append(out, s)
	}
	return out
}

func segBounds(segs []Seg) Rect {
	r := EmptyRect()
	for _, s := range segs {
		r = r.Add(s.A).Add(s.B)
	}
	return r
}

// crossings returns the sorted x where the outline crosses the horizontal line at y.
func crossings(segs []Seg, y float64) []float64 {
	var xs []float64
	for _, s := range segs {
		if (s.A.Y > y) != (s.B.Y > y) {
			xs = append(xs, s.A.X+(y-s.A.Y)*(s.B.X-s.A.X)/(s.B.Y-s.A.Y))
		}
	}
	sort.Float64s(xs)
	return xs
}

// Transform rotates local point p by rot degrees (KiCad: CCW positive with Y down => clockwise on screen) and offsets by at.
func Transform(p, at Pt, rotDeg float64) Pt {
	if rotDeg == 0 {
		return p.Add(at)
	}
	a := -rotDeg * math.Pi / 180
	c, s := math.Cos(a), math.Sin(a)
	return Pt{at.X + p.X*c - p.Y*s, at.Y + p.X*s + p.Y*c}
}

// RotRect returns corners of a w x h rectangle centered at c rotated rotDeg.
func RotRect(c Pt, w, h, rotDeg float64) [4]Pt {
	hw, hh := w/2, h/2
	loc := [4]Pt{{-hw, -hh}, {hw, -hh}, {hw, hh}, {-hw, hh}}
	var out [4]Pt
	for i, p := range loc {
		out[i] = Transform(p, c, rotDeg)
	}
	return out
}

// PolyArea returns signed polygon area.
func PolyArea(p []Pt) float64 {
	a := 0.0
	for i := range p {
		j := (i + 1) % len(p)
		a += p[i].X*p[j].Y - p[j].X*p[i].Y
	}
	return a / 2
}

// InPoly is an even-odd point-in-polygon test.
func InPoly(p Pt, poly []Pt) bool {
	in := false
	for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
		a, b := poly[i], poly[j]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < (b.X-a.X)*(p.Y-a.Y)/(b.Y-a.Y)+a.X {
			in = !in
		}
	}
	return in
}

// InConvexQuad tests point in a (convex) rotated rectangle.
func InConvexQuad(p Pt, q [4]Pt) bool {
	sign := 0.0
	for i := 0; i < 4; i++ {
		c := cross(q[i], q[(i+1)%4], p)
		if c == 0 {
			continue
		}
		if sign == 0 {
			sign = c
		} else if (c > 0) != (sign > 0) {
			return false
		}
	}
	return true
}

// ArcThrough tessellates the circular arc through a, m, e into n segments (n+1 points).
func ArcThrough(a, m, e Pt, n int) []Pt {
	ax, ay := a.X, a.Y
	bx, by := m.X, m.Y
	cx, cy := e.X, e.Y
	d := 2 * (ax*(by-cy) + bx*(cy-ay) + cx*(ay-by))
	if math.Abs(d) < 1e-12 {
		return []Pt{a, e}
	}
	ux := ((ax*ax+ay*ay)*(by-cy) + (bx*bx+by*by)*(cy-ay) + (cx*cx+cy*cy)*(ay-by)) / d
	uy := ((ax*ax+ay*ay)*(cx-bx) + (bx*bx+by*by)*(ax-cx) + (cx*cx+cy*cy)*(bx-ax)) / d
	c := Pt{ux, uy}
	r := c.Dist(a)
	a0 := math.Atan2(ay-uy, ax-ux)
	am := math.Atan2(by-uy, bx-ux)
	a1 := math.Atan2(cy-uy, cx-ux)
	norm := func(x float64) float64 {
		for x < 0 {
			x += 2 * math.Pi
		}
		for x >= 2*math.Pi {
			x -= 2 * math.Pi
		}
		return x
	}
	sweep := norm(a1 - a0)
	if norm(am-a0) > sweep { // goes the other way
		sweep -= 2 * math.Pi
	}
	out := make([]Pt, 0, n+1)
	for i := 0; i <= n; i++ {
		t := a0 + sweep*float64(i)/float64(n)
		out = append(out, Pt{c.X + r*math.Cos(t), c.Y + r*math.Sin(t)})
	}
	return out
}
