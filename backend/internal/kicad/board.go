package kicad

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"boardcheck/internal/geom"
)

// Board is the subset of a KiCad PCB that the analyses need. All units are mm.
type Board struct {
	Version      string
	Thickness    float64            // board thickness
	CopperLayers []string           // ordered, e.g. F.Cu, In1.Cu, B.Cu
	CopperThick  map[string]float64 // per copper layer, mm (default 0.035 = 1oz)
	Outline      []geom.Seg         // Edge.Cuts as line segments (arcs/circles tessellated)
	BBox         geom.Rect
	Nets         []string
	Footprints   []*Footprint
	Tracks       []Track
	Vias         []Via
	Zones        []Zone
	Warnings     []string
}

type Footprint struct {
	Ref        string
	Value      string
	Lib        string // footprint lib id, e.g. Resistor_SMD:R_0805_2012Metric
	At         geom.Pt
	Rot        float64
	Layer      string // F.Cu or B.Cu
	SMD        bool
	THT        bool
	ExcludeBOM bool
	DNP        bool
	Pads       []*Pad
	Notes      []string  // descr, tags and the text properties other than reference and value
	Models     []string  // 3D model files
	Courtyard  geom.Rect // absolute bbox of courtyard (or pads if none)
	// CourtyardOutline is the drawn courtyard on the footprint's own side, absolute; empty if there is none.
	CourtyardOutline []geom.Seg
}

type Pad struct {
	Number string
	Func   string // pin name from the schematic, e.g. PA8; empty in many files
	Kind   string // smd, thru_hole, np_thru_hole, connect
	Shape  string
	At     geom.Pt // absolute
	W, H   float64 // size in pad-local frame
	Rot    float64 // absolute rotation (deg)
	Drill  float64
	Layers []string // resolved copper layers
	Net    string
	Ref    string
}

// Corners returns the rotated rectangle of the pad.
func (p *Pad) Corners() [4]geom.Pt {
	return geom.RotRect(p.At, p.W, p.H, p.Rot)
}

func (p *Pad) Bounds() geom.Rect {
	c := p.Corners()
	r := geom.EmptyRect()
	for _, q := range c {
		r = r.Add(q)
	}
	return r
}

// ID is "REF.PAD".
func (p *Pad) ID() string { return p.Ref + "." + p.Number }

type Track struct {
	A, B  geom.Pt
	Width float64
	Layer string
	Net   string
}

type Via struct {
	At     geom.Pt
	Size   float64
	Drill  float64
	Layers []string
	Net    string
}

type Zone struct {
	Net          string
	Layers       []string
	Outline      []geom.Pt
	Filled       map[string][][]geom.Pt // per-layer filled polygons
	SolidConnect bool                   // pads connected solid (no thermal relief)
	ThermalGap   float64
	SpokeWidth   float64
	Clearance    float64
}

// Area returns filled area of the zone on a layer (mm^2).
func (z *Zone) Area(layer string) float64 {
	a := 0.0
	for _, poly := range z.Filled[layer] {
		a += math.Abs(geom.PolyArea(poly))
	}
	return a
}

// ParseBoard parses .kicad_pcb text.
func ParseBoard(src string) (*Board, error) {
	root, err := Parse(src)
	if err != nil {
		return nil, err
	}
	b := &Board{CopperThick: map[string]float64{}, Thickness: 1.6, BBox: geom.EmptyRect()}
	b.Version = root.Child("version").Str(1)
	if g := root.Child("general"); g != nil {
		if t := g.Child("thickness"); t != nil && t.Float(1) > 0 {
			b.Thickness = t.Float(1)
		}
	}

	// Net table (legacy format: (net 3 "GND")), new format uses names directly.
	netByNum := map[string]string{}
	netSet := map[string]bool{}
	for _, n := range root.Children("net") {
		if len(n.Kids) >= 3 {
			netByNum[n.Str(1)] = n.Str(2)
			if n.Str(2) != "" {
				netSet[n.Str(2)] = true
			}
		}
	}
	netName := func(n *Node) string {
		if n == nil {
			return ""
		}
		if len(n.Kids) >= 3 { // (net 3 "GND")
			return n.Str(2)
		}
		s := n.Str(1)
		if name, ok := netByNum[s]; ok && isInt(s) {
			return name
		}
		return s
	}

	// Layers
	if ls := root.Child("layers"); ls != nil {
		type cl struct {
			id   int
			name string
		}
		var cls []cl
		for _, l := range ls.Kids {
			if !l.IsList {
				continue
			}
			name := l.Str(1)
			if strings.HasSuffix(name, ".Cu") {
				id, _ := strconv.Atoi(l.Head())
				cls = append(cls, cl{id, name})
			}
		}
		sort.SliceStable(cls, func(i, j int) bool { return copperOrder(cls[i].name) < copperOrder(cls[j].name) })
		for _, c := range cls {
			b.CopperLayers = append(b.CopperLayers, c.name)
		}
	}
	if len(b.CopperLayers) == 0 {
		b.CopperLayers = []string{"F.Cu", "B.Cu"}
	}
	for _, l := range b.CopperLayers {
		b.CopperThick[l] = 0.035
	}
	if setup := root.Child("setup"); setup != nil {
		if st := setup.Child("stackup"); st != nil {
			for _, l := range st.Children("layer") {
				name := l.Str(1)
				if t := l.Child("thickness"); t != nil && strings.HasSuffix(name, ".Cu") && t.Float(1) > 0 {
					b.CopperThick[name] = t.Float(1)
				}
			}
		}
	}

	// Board outline
	for _, k := range root.Kids {
		if !k.IsList {
			continue
		}
		switch k.Head() {
		case "gr_line", "gr_rect", "gr_arc", "gr_circle", "gr_poly":
			if layerOf(k) == "Edge.Cuts" {
				b.Outline = append(b.Outline, shapeSegs(k, geom.Pt{}, 0)...)
			}
		}
	}

	// Footprints
	for _, fn := range root.Children("footprint") {
		b.Footprints = append(b.Footprints, parseFootprint(fn, netName, &b.Outline))
	}
	for _, fn := range root.Children("module") { // KiCad 5
		b.Footprints = append(b.Footprints, parseFootprint(fn, netName, &b.Outline))
	}

	// Tracks
	for _, s := range root.Children("segment") {
		b.Tracks = append(b.Tracks, Track{
			A: pt(s.Child("start")), B: pt(s.Child("end")),
			Width: s.Child("width").Float(1), Layer: layerOf(s), Net: netName(s.Child("net")),
		})
	}
	for _, s := range root.Children("arc") {
		a, m, e := pt(s.Child("start")), pt(s.Child("mid")), pt(s.Child("end"))
		pts := geom.ArcThrough(a, m, e, 8)
		for i := 1; i < len(pts); i++ {
			b.Tracks = append(b.Tracks, Track{A: pts[i-1], B: pts[i], Width: s.Child("width").Float(1), Layer: layerOf(s), Net: netName(s.Child("net"))})
		}
	}
	for _, v := range root.Children("via") {
		via := Via{At: pt(v.Child("at")), Size: v.Child("size").Float(1), Drill: v.Child("drill").Float(1), Net: netName(v.Child("net"))}
		ls := v.Child("layers").Atoms()
		via.Layers = b.spanLayers(ls)
		b.Vias = append(b.Vias, via)
	}

	// Zones
	for _, zn := range root.Children("zone") {
		z := Zone{Net: netName(zn.Child("net")), Filled: map[string][][]geom.Pt{}}
		if l := zn.Child("layer"); l != nil {
			z.Layers = []string{l.Str(1)}
		} else if l := zn.Child("layers"); l != nil {
			z.Layers = b.expandLayers(l.Atoms())
		}
		if net := zn.Child("net_name"); net != nil && z.Net == "" {
			z.Net = net.Str(1)
		}
		if cp := zn.Child("connect_pads"); cp != nil {
			z.SolidConnect = cp.HasAtom("yes")
			z.Clearance = cp.Child("clearance").Float(1)
		}
		if f := zn.Child("fill"); f != nil {
			z.ThermalGap = f.Child("thermal_gap").Float(1)
			z.SpokeWidth = f.Child("thermal_bridge_width").Float(1)
		}
		if z.SpokeWidth == 0 {
			z.SpokeWidth = 0.5
		}
		if z.ThermalGap == 0 {
			z.ThermalGap = 0.5
		}
		if p := zn.Child("polygon"); p != nil {
			z.Outline = pts(p.Child("pts"))
		}
		for _, fp := range zn.Children("filled_polygon") {
			layer := layerOf(fp)
			if layer == "" && len(z.Layers) == 1 {
				layer = z.Layers[0]
			}
			z.Filled[layer] = append(z.Filled[layer], pts(fp.Child("pts")))
		}
		if z.Net == "" { // keepout / rule area
			continue
		}
		b.Zones = append(b.Zones, z)
	}

	// Nets
	for _, t := range b.Tracks {
		netSet[t.Net] = true
	}
	for _, f := range b.Footprints {
		for _, p := range f.Pads {
			netSet[p.Net] = true
		}
	}
	delete(netSet, "")
	for n := range netSet {
		b.Nets = append(b.Nets, n)
	}
	sort.Strings(b.Nets)

	// BBox
	for _, s := range b.Outline {
		b.BBox = b.BBox.Add(s.A).Add(s.B)
	}
	if b.BBox.Empty() {
		b.Warnings = append(b.Warnings, "no Edge.Cuts outline found; using copper extents")
		for _, t := range b.Tracks {
			b.BBox = b.BBox.Add(t.A).Add(t.B)
		}
		for _, f := range b.Footprints {
			b.BBox = b.BBox.Union(f.Courtyard)
		}
		b.BBox = b.BBox.Grow(1)
		r := b.BBox
		b.Outline = []geom.Seg{{A: r.Min, B: geom.Pt{X: r.Max.X, Y: r.Min.Y}}, {A: geom.Pt{X: r.Max.X, Y: r.Min.Y}, B: r.Max}, {A: r.Max, B: geom.Pt{X: r.Min.X, Y: r.Max.Y}}, {A: geom.Pt{X: r.Min.X, Y: r.Max.Y}, B: r.Min}}
	}
	return b, nil
}

func parseFootprint(fn *Node, netName func(*Node) string, outline *[]geom.Seg) *Footprint {
	f := &Footprint{Lib: fn.Str(1), Layer: layerOf(fn)}
	at := fn.Child("at")
	f.At = pt(at)
	f.Rot = at.Float(3)
	for _, p := range fn.Children("property") {
		switch p.Str(1) {
		case "Reference":
			f.Ref = p.Str(2)
		case "Value":
			f.Value = p.Str(2)
		default:
			f.Notes = append(f.Notes, p.Str(2))
		}
	}
	f.Notes = append(f.Notes, fn.Child("descr").Str(1), fn.Child("tags").Str(1))
	for _, m := range fn.Children("model") {
		f.Models = append(f.Models, m.Str(1))
	}
	for _, t := range fn.Children("fp_text") { // KiCad <= 7
		switch t.Str(1) {
		case "reference":
			if f.Ref == "" {
				f.Ref = t.Str(2)
			}
		case "value":
			if f.Value == "" {
				f.Value = t.Str(2)
			}
		}
	}
	if a := fn.Child("attr"); a != nil {
		f.SMD = a.HasAtom("smd")
		f.THT = a.HasAtom("through_hole")
		f.ExcludeBOM = a.HasAtom("exclude_from_bom") || a.HasAtom("virtual")
		f.DNP = a.HasAtom("dnp")
	}
	if fn.Child("dnp") != nil && fn.Child("dnp").Str(1) != "no" {
		f.DNP = true
	}
	back := f.Layer == "B.Cu"
	court := geom.EmptyRect()
	for _, k := range fn.Kids {
		if !k.IsList {
			continue
		}
		switch k.Head() {
		case "fp_line", "fp_rect", "fp_circle", "fp_arc", "fp_poly":
			l := layerOf(k)
			if l == "F.CrtYd" || l == "B.CrtYd" {
				segs := shapeSegs(k, f.At, f.Rot)
				for _, s := range segs {
					court = court.Add(s.A).Add(s.B)
				}
				if (l == "B.CrtYd") == back {
					f.CourtyardOutline = append(f.CourtyardOutline, segs...)
				}
			}
			if l == "Edge.Cuts" {
				*outline = append(*outline, shapeSegs(k, f.At, f.Rot)...)
			}
		}
	}
	for _, pn := range fn.Children("pad") {
		p := &Pad{Number: pn.Str(1), Kind: pn.Str(2), Shape: pn.Str(3), Ref: f.Ref}
		pa := pn.Child("at")
		local := pt(pa)
		p.At = geom.Transform(local, f.At, f.Rot)
		p.Rot = pa.Float(3)
		if len(pa.Kids) < 4 {
			p.Rot = f.Rot
		}
		sz := pn.Child("size")
		p.W, p.H = sz.Float(1), sz.Float(2)
		if d := pn.Child("drill"); d != nil {
			if d.Str(1) == "oval" {
				p.Drill = math.Min(d.Float(2), d.Float(3))
			} else {
				p.Drill = d.Float(1)
			}
		}
		p.Net = netName(pn.Child("net"))
		p.Func = pn.Child("pinfunction").Str(1)
		for _, l := range pn.Child("layers").Atoms() {
			switch {
			case l == "*.Cu":
				p.Layers = append(p.Layers, "*.Cu")
			case l == "F&B.Cu":
				p.Layers = append(p.Layers, "F.Cu", "B.Cu")
			case strings.HasSuffix(l, ".Cu"):
				p.Layers = append(p.Layers, l)
			}
		}
		f.Pads = append(f.Pads, p)
		if p.Kind != "np_thru_hole" {
			court = court.Union(p.Bounds())
		}
	}
	if court.Empty() {
		court = geom.Rect{Min: f.At, Max: f.At}.Grow(0.5)
	}
	f.Courtyard = court
	return f
}

// ResolvePadLayers replaces "*.Cu" with the board's copper layers.
func (b *Board) ResolvePadLayers() {
	for _, f := range b.Footprints {
		for _, p := range f.Pads {
			var out []string
			for _, l := range p.Layers {
				if l == "*.Cu" {
					out = append(out, b.CopperLayers...)
				} else {
					out = append(out, l)
				}
			}
			p.Layers = dedupe(out)
		}
	}
}

func (b *Board) spanLayers(ls []string) []string {
	if len(ls) == 2 {
		i, j := indexOf(b.CopperLayers, ls[0]), indexOf(b.CopperLayers, ls[1])
		if i >= 0 && j >= 0 {
			if i > j {
				i, j = j, i
			}
			return append([]string{}, b.CopperLayers[i:j+1]...)
		}
	}
	return b.expandLayers(ls)
}

func (b *Board) expandLayers(ls []string) []string {
	var out []string
	for _, l := range ls {
		switch l {
		case "*.Cu":
			out = append(out, b.CopperLayers...)
		case "F&B.Cu":
			out = append(out, "F.Cu", "B.Cu")
		default:
			out = append(out, l)
		}
	}
	return dedupe(out)
}

// FootprintByRef returns footprint by reference designator.
func (b *Board) FootprintByRef(ref string) *Footprint {
	for _, f := range b.Footprints {
		if f.Ref == ref {
			return f
		}
	}
	return nil
}

// Pads returns all pads.
func (b *Board) Pads() []*Pad {
	var out []*Pad
	for _, f := range b.Footprints {
		out = append(out, f.Pads...)
	}
	return out
}

// ---- helpers ----

func pt(n *Node) geom.Pt {
	if n == nil {
		return geom.Pt{}
	}
	return geom.Pt{X: n.Float(1), Y: n.Float(2)}
}

func pts(n *Node) []geom.Pt {
	var out []geom.Pt
	if n == nil {
		return out
	}
	for _, k := range n.Children("xy") {
		out = append(out, pt(k))
	}
	for _, a := range n.Children("arc") { // arcs inside polygons
		pp := geom.ArcThrough(pt(a.Child("start")), pt(a.Child("mid")), pt(a.Child("end")), 6)
		out = append(out, pp...)
	}
	return out
}

func layerOf(n *Node) string {
	if l := n.Child("layer"); l != nil {
		return l.Str(1)
	}
	return ""
}

// shapeSegs converts a graphic shape into segments, transformed by a footprint placement.
func shapeSegs(k *Node, at geom.Pt, rot float64) []geom.Seg {
	tr := func(p geom.Pt) geom.Pt { return geom.Transform(p, at, rot) }
	var out []geom.Seg
	switch {
	case strings.HasSuffix(k.Head(), "_line"):
		out = append(out, geom.Seg{A: tr(pt(k.Child("start"))), B: tr(pt(k.Child("end")))})
	case strings.HasSuffix(k.Head(), "_rect"):
		s, e := pt(k.Child("start")), pt(k.Child("end"))
		c := []geom.Pt{s, {X: e.X, Y: s.Y}, e, {X: s.X, Y: e.Y}}
		for i := range c {
			out = append(out, geom.Seg{A: tr(c[i]), B: tr(c[(i+1)%4])})
		}
	case strings.HasSuffix(k.Head(), "_circle"):
		c, e := pt(k.Child("center")), pt(k.Child("end"))
		r := c.Dist(e)
		const n = 32
		for i := 0; i < n; i++ {
			a0, a1 := 2*math.Pi*float64(i)/n, 2*math.Pi*float64(i+1)/n
			out = append(out, geom.Seg{
				A: tr(geom.Pt{X: c.X + r*math.Cos(a0), Y: c.Y + r*math.Sin(a0)}),
				B: tr(geom.Pt{X: c.X + r*math.Cos(a1), Y: c.Y + r*math.Sin(a1)}),
			})
		}
	case strings.HasSuffix(k.Head(), "_arc"):
		var p []geom.Pt
		if k.Child("mid") != nil {
			p = geom.ArcThrough(pt(k.Child("start")), pt(k.Child("mid")), pt(k.Child("end")), 16)
		} else { // KiCad 5: (start center) (end startpoint) (angle deg)
			c, s := pt(k.Child("start")), pt(k.Child("end"))
			ang := k.Child("angle").Float(1) * math.Pi / 180
			r, a0 := c.Dist(s), math.Atan2(s.Y-c.Y, s.X-c.X)
			for i := 0; i <= 16; i++ {
				a := a0 + ang*float64(i)/16
				p = append(p, geom.Pt{X: c.X + r*math.Cos(a), Y: c.Y + r*math.Sin(a)})
			}
		}
		for i := 1; i < len(p); i++ {
			out = append(out, geom.Seg{A: tr(p[i-1]), B: tr(p[i])})
		}
	case strings.HasSuffix(k.Head(), "_poly"):
		p := pts(k.Child("pts"))
		for i := range p {
			out = append(out, geom.Seg{A: tr(p[i]), B: tr(p[(i+1)%len(p)])})
		}
	}
	return out
}

func copperOrder(name string) int {
	switch name {
	case "F.Cu":
		return 0
	case "B.Cu":
		return 1000
	}
	if strings.HasPrefix(name, "In") {
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "In"), ".Cu"))
		return n
	}
	return 500
}

func isInt(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func indexOf(ss []string, s string) int {
	for i, x := range ss {
		if x == s {
			return i
		}
	}
	return -1
}

func dedupe(ss []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range ss {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
