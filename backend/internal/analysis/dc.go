package analysis

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"boardcheck/internal/geom"
	"boardcheck/internal/kicad"
	"boardcheck/internal/sim"
)

// Copper constants.
const (
	rhoCu20   = 1.724e-5 // ohm*mm at 20 °C
	alphaCu   = 0.00393
	ipcKExt   = 0.048 // IPC-2221 external layers (I in A, dT in °C, A in mil^2)
	ipcKInt   = 0.024
	mm2ToMil2 = 1550.0031
)

func rhoAt(tc float64) float64 { return rhoCu20 * (1 + alphaCu*(tc-20)) }

// ipcRise returns the IPC-2221 temperature rise of a conductor of cross-section areaMM2 carrying i amps.
func ipcRise(i, areaMM2 float64, external bool) float64 {
	if i <= 0 || areaMM2 <= 0 {
		return 0
	}
	k := ipcKExt
	if !external {
		k = ipcKInt
	}
	return math.Pow(math.Abs(i)/(k*math.Pow(areaMM2*mm2ToMil2, 0.725)), 1/0.44)
}

// ipcAmpacity returns the current that gives a dT rise.
func ipcAmpacity(dT, areaMM2 float64, external bool) float64 {
	k := ipcKExt
	if !external {
		k = ipcKInt
	}
	return k * math.Pow(dT, 0.44) * math.Pow(areaMM2*mm2ToMil2, 0.725)
}

// Element kinds in the conduction network.
const (
	ElTrack   = "track"
	ElVia     = "via"
	ElSpoke   = "thermal_relief"
	ElPadLink = "pad"
	ElBarrel  = "pth_barrel"
	ElZone    = "zone"
)

// Element is a conductor in the network with a measured current after solving.
type Element struct {
	Kind     string  `json:"kind"`
	Net      string  `json:"net"`
	Layer    string  `json:"layer,omitempty"`
	A        geom.Pt `json:"a"`
	B        geom.Pt `json:"b"`
	Width    float64 `json:"width,omitempty"` // mm (track/spoke width, via drill)
	AreaMM2  float64 `json:"areaMm2"`         // conducting cross-section
	CurrentA float64 `json:"currentA"`
	DropMV   float64 `json:"dropMv"`
	PowerW   float64 `json:"powerW"`
	JAmm2    float64 `json:"jAmm2"`  // current density
	RiseC    float64 `json:"riseC"`  // IPC-2221 self-heating
	LimitA   float64 `json:"limitA"` // current for 10 °C rise
	Ref      string  `json:"ref,omitempty"`
	n1, n2   int
	g        float64
	external bool
}

// LoadResult is the electrical state seen at one load.
type LoadResult struct {
	Ref        string  `json:"ref"`
	Net        string  `json:"net"`
	ReturnNet  string  `json:"returnNet"`
	CurrentA   float64 `json:"currentA"`
	SupplyV    float64 `json:"supplyV"` // voltage at load pins on the supply net
	ReturnV    float64 `json:"returnV"` // ground bounce at load pins
	EffectiveV float64 `json:"effectiveV"`
	DropPct    float64 `json:"dropPct"`
	Connected  bool    `json:"connected"`
	Assumed    bool    `json:"assumed,omitempty"`
}

// NetResult is the DC solution of one net.
type NetResult struct {
	Net       string    `json:"net"`
	VoltageV  float64   `json:"voltageV"`
	IsReturn  bool      `json:"isReturn"`
	TotalA    float64   `json:"totalA"`
	MaxDropMV float64   `json:"maxDropMv"`
	CopperW   float64   `json:"copperLossW"`
	Nodes     int       `json:"nodes"`
	Elements  []Element `json:"topElements"` // worst elements only
	Unreached []string  `json:"unreachedPads,omitempty"`
	Converged bool      `json:"converged"`
	all       []Element
	padV      map[string]float64 // pad id -> volts
	ZoneCellJ float64            `json:"zoneMaxJAmm2"`
}

type nodeKey struct {
	layer string
	x, y  int64
}

type netBuilder struct {
	b        *kicad.Board
	net      string
	sys      *sim.System
	nodes    map[nodeKey]int
	pos      []geom.Pt
	elements []Element
	rho      float64                       // at opt.TempC
	tempAt   func(string, geom.Pt) float64 // nil: uniform temperature
	plating  float64
	padNode  map[*kicad.Pad]map[string]int // pad -> layer -> node
	cells    map[string]*cellGrid
}

type cellGrid struct {
	layer  string
	origin geom.Pt
	size   float64
	nx, ny int
	node   []int // -1 if not filled
}

func (g *cellGrid) at(p geom.Pt) int {
	i := int(math.Floor((p.X - g.origin.X) / g.size))
	j := int(math.Floor((p.Y - g.origin.Y) / g.size))
	if i < 0 || j < 0 || i >= g.nx || j >= g.ny {
		return -1
	}
	return g.node[j*g.nx+i]
}

func (nb *netBuilder) node(layer string, p geom.Pt) int {
	k := nodeKey{layer, int64(math.Round(p.X * 1000)), int64(math.Round(p.Y * 1000))}
	if n, ok := nb.nodes[k]; ok {
		return n
	}
	n := nb.sys.AddNode()
	nb.nodes[k] = n
	nb.pos = append(nb.pos, p)
	return n
}

func (nb *netBuilder) thick(layer string) float64 {
	if t := nb.b.CopperThick[layer]; t > 0 {
		return t
	}
	return 0.035
}

func (nb *netBuilder) external(layer string) bool { return layer == "F.Cu" || layer == "B.Cu" }

func (nb *netBuilder) add(e Element, g float64) {
	if e.n1 == e.n2 || g <= 0 {
		return
	}
	if nb.tempAt != nil { // g was computed at the uniform temperature: correct it for the local one
		n := 1 + min(8, int(e.A.Dist(e.B)))
		r := 0.0
		for k := 0; k < n; k++ {
			r += rhoAt(nb.tempAt(e.Layer, e.A.Add(e.B.Sub(e.A).Mul((float64(k)+0.5)/float64(n)))))
		}
		g *= nb.rho * float64(n) / r
	}
	e.g = g
	e.Net = nb.net
	nb.sys.Conductance(e.n1, e.n2, g)
	nb.elements = append(nb.elements, e)
}

// DCOptions tune the network solve.
type DCOptions struct {
	TempC     float64                               // uniform copper temperature
	TempAt    func(layer string, p geom.Pt) float64 // local copper temperature, overrides TempC
	PlatingUm float64
	MaxCells  int
}

// buildNet constructs the conduction network for one net.
func buildNet(b *kicad.Board, net string, opt DCOptions) *netBuilder {
	nb := &netBuilder{b: b, net: net, sys: sim.NewSystem(0), nodes: map[nodeKey]int{}, rho: rhoAt(opt.TempC), tempAt: opt.TempAt, plating: opt.PlatingUm / 1000, padNode: map[*kicad.Pad]map[string]int{}, cells: map[string]*cellGrid{}}
	layerH := b.Thickness / math.Max(1, float64(len(b.CopperLayers)-1))

	var tracks []kicad.Track
	for _, t := range b.Tracks {
		if t.Net == net {
			tracks = append(tracks, t)
		}
	}
	var vias []kicad.Via
	for _, v := range b.Vias {
		if v.Net == net {
			vias = append(vias, v)
		}
	}
	var pads []*kicad.Pad
	for _, p := range b.Pads() {
		if p.Net == net && p.Kind != "np_thru_hole" {
			pads = append(pads, p)
		}
	}

	// Pad nodes, plus PTH barrels between layers.
	for _, p := range pads {
		nb.padNode[p] = map[string]int{}
		var prev = -1
		for _, l := range b.CopperLayers {
			if !contains(p.Layers, l) {
				continue
			}
			n := nb.node(l, p.At)
			nb.padNode[p][l] = n
			if prev >= 0 && p.Drill > 0 {
				d := p.Drill
				area := math.Pi * ((d/2+nb.plating)*(d/2+nb.plating) - (d/2)*(d/2))
				nb.add(Element{Kind: ElBarrel, A: p.At, B: p.At, Width: d, AreaMM2: area, Ref: p.ID(), n1: prev, n2: n, external: true}, area/(nb.rho*layerH))
			}
			prev = n
		}
	}
	// Via barrels.
	type viaNodes struct {
		v     kicad.Via
		nodes map[string]int
	}
	var vns []viaNodes
	for _, v := range vias {
		vn := viaNodes{v, map[string]int{}}
		prev := -1
		for _, l := range v.Layers {
			n := nb.node(l, v.At)
			vn.nodes[l] = n
			if prev >= 0 {
				d := v.Drill
				area := math.Pi * ((d/2+nb.plating)*(d/2+nb.plating) - (d/2)*(d/2))
				nb.add(Element{Kind: ElVia, Layer: l, A: v.At, B: v.At, Width: d, AreaMM2: area, n1: prev, n2: n, external: true}, area/(nb.rho*layerH))
			}
			prev = n
		}
		vns = append(vns, vn)
	}

	// Split tracks at T-junctions: an endpoint lying on another track's body.
	splits := make([][]geom.Pt, len(tracks))
	for i, t := range tracks {
		for _, e := range []geom.Pt{t.A, t.B} {
			for j, u := range tracks {
				if i == j || u.Layer != t.Layer {
					continue
				}
				if e.Near(u.A, 1e-3) || e.Near(u.B, 1e-3) {
					continue
				}
				if (geom.Seg{A: u.A, B: u.B}).DistPt(e) <= u.Width/2 {
					splits[j] = append(splits[j], e)
				}
			}
		}
	}
	for i, t := range tracks {
		pts := []geom.Pt{t.A}
		if len(splits[i]) > 0 {
			d := t.B.Sub(t.A)
			l2 := d.Dot(d)
			sp := splits[i]
			sort.Slice(sp, func(a, c int) bool { return sp[a].Sub(t.A).Dot(d) < sp[c].Sub(t.A).Dot(d) })
			for _, s := range sp {
				if l2 == 0 {
					break
				}
				tt := s.Sub(t.A).Dot(d) / l2
				pts = append(pts, t.A.Add(d.Mul(math.Max(0, math.Min(1, tt)))))
			}
		}
		pts = append(pts, t.B)
		th := nb.thick(t.Layer)
		for k := 1; k < len(pts); k++ {
			a, c := pts[k-1], pts[k]
			L := math.Max(a.Dist(c), 1e-3)
			area := t.Width * th
			nb.add(Element{Kind: ElTrack, Layer: t.Layer, A: a, B: c, Width: t.Width, AreaMM2: area, n1: nb.node(t.Layer, a), n2: nb.node(t.Layer, c), external: nb.external(t.Layer)}, area/(nb.rho*L))
		}
	}

	// Link track endpoints to pads and vias they land in.
	for _, t := range tracks {
		th := nb.thick(t.Layer)
		for _, e := range []geom.Pt{t.A, t.B} {
			en := nb.node(t.Layer, e)
			for _, p := range pads {
				pn, ok := nb.padNode[p][t.Layer]
				if !ok || pn == en {
					continue
				}
				q := geom.RotRect(p.At, p.W+0.02, p.H+0.02, p.Rot)
				if geom.InConvexQuad(e, q) || e.Dist(p.At) <= math.Max(p.W, p.H)/2 {
					d := math.Max(e.Dist(p.At), 0.05)
					w := math.Max(t.Width, math.Min(p.W, p.H))
					nb.add(Element{Kind: ElPadLink, Layer: t.Layer, A: e, B: p.At, Width: w, AreaMM2: w * th, Ref: p.ID(), n1: en, n2: pn, external: nb.external(t.Layer)}, w*th/(nb.rho*d))
				}
			}
			for _, vn := range vns {
				vnode, ok := vn.nodes[t.Layer]
				if !ok || vnode == en {
					continue
				}
				if e.Dist(vn.v.At) <= vn.v.Size/2+1e-3 {
					d := math.Max(e.Dist(vn.v.At), 0.02)
					nb.add(Element{Kind: ElPadLink, Layer: t.Layer, A: e, B: vn.v.At, Width: vn.v.Size, AreaMM2: vn.v.Size * th, n1: en, n2: vnode, external: nb.external(t.Layer)}, vn.v.Size*th/(nb.rho*d))
				}
			}
		}
	}
	// Vias sitting inside pads (via-in-pad) connect too.
	for _, vn := range vns {
		for _, p := range pads {
			for l, pn := range nb.padNode[p] {
				vnode, ok := vn.nodes[l]
				if !ok || vnode == pn {
					continue
				}
				if geom.InConvexQuad(vn.v.At, geom.RotRect(p.At, p.W, p.H, p.Rot)) {
					th := nb.thick(l)
					d := math.Max(vn.v.At.Dist(p.At), 0.05)
					nb.add(Element{Kind: ElPadLink, Layer: l, A: vn.v.At, B: p.At, Width: vn.v.Size, AreaMM2: vn.v.Size * th, n1: vnode, n2: pn, external: nb.external(l)}, vn.v.Size*th/(nb.rho*d))
				}
			}
		}
	}

	// Zones: rasterise fills into a sheet-resistance grid.
	for _, z := range b.Zones {
		if z.Net != net {
			continue
		}
		for _, layer := range z.Layers {
			polys := z.Filled[layer]
			if len(polys) == 0 {
				continue
			}
			area := z.Area(layer)
			cs := math.Max(0.2, math.Min(1.0, math.Sqrt(area/float64(max(1000, opt.MaxCells)))))
			g := nb.rasterZone(layer, polys, cs)
			if g == nil {
				continue
			}
			th := nb.thick(layer)
			// pads
			for _, p := range pads {
				pn, ok := nb.padNode[p][layer]
				if !ok {
					continue
				}
				nb.connectPadToZone(p, pn, z, g, th)
			}
			// vias: solid connection
			for _, vn := range vns {
				vnode, ok := vn.nodes[layer]
				if !ok {
					continue
				}
				r := vn.v.Size / 2
				for _, off := range []geom.Pt{{}, {X: r + cs/2}, {X: -r - cs/2}, {Y: r + cs/2}, {Y: -r - cs/2}} {
					if c := g.at(vn.v.At.Add(off)); c >= 0 {
						nb.add(Element{Kind: ElPadLink, Layer: layer, A: vn.v.At, B: vn.v.At.Add(off), Width: vn.v.Size, AreaMM2: vn.v.Size * th, n1: vnode, n2: c, external: nb.external(layer)}, 2*th/nb.rho)
					}
				}
			}
			// track endpoints
			for _, t := range tracks {
				if t.Layer != layer {
					continue
				}
				for _, e := range []geom.Pt{t.A, t.B} {
					if c := g.at(e); c >= 0 {
						en := nb.node(layer, e)
						nb.add(Element{Kind: ElPadLink, Layer: layer, A: e, B: e, Width: t.Width, AreaMM2: t.Width * th, n1: en, n2: c, external: nb.external(layer)}, t.Width*th/(nb.rho*cs/2))
					}
				}
			}
		}
	}
	return nb
}

// rasterZone creates cell nodes for the filled polygons. Each KiCad filled
// polygon is one connected copper island, so cells are tagged with their polygon
// and only joined to neighbours of the same polygon. Thin necks that the grid
// cannot resolve would split an island in two; those pieces are re-joined with a
// narrow link so the topology (not the exact resistance) of the fill is kept.
func (nb *netBuilder) rasterZone(layer string, polys [][]geom.Pt, cs float64) *cellGrid {
	bb := geom.EmptyRect()
	for _, p := range polys {
		for _, q := range p {
			bb = bb.Add(q)
		}
	}
	if bb.Empty() {
		return nil
	}
	g := &cellGrid{layer: layer, origin: bb.Min, size: cs, nx: int(math.Ceil(bb.W()/cs)) + 1, ny: int(math.Ceil(bb.H()/cs)) + 1}
	g.node = make([]int, g.nx*g.ny)
	owner := make([]int, g.nx*g.ny)
	for i := range g.node {
		g.node[i] = -1
		owner[i] = -1
	}
	claim := func(ci, pi int) {
		if owner[ci] >= 0 {
			return
		}
		owner[ci] = pi
		g.node[ci] = nb.sys.AddNode()
		nb.pos = append(nb.pos, geom.Pt{X: g.origin.X + (float64(ci%g.nx)+0.5)*cs, Y: g.origin.Y + (float64(ci/g.nx)+0.5)*cs})
	}
	xs := make([]float64, 0, 64)
	for pi, poly := range polys {
		for j := 0; j < g.ny; j++ {
			y := g.origin.Y + (float64(j)+0.5)*cs
			xs = xs[:0]
			for k := range poly {
				a, b := poly[k], poly[(k+1)%len(poly)]
				if (a.Y > y) != (b.Y > y) {
					xs = append(xs, a.X+(y-a.Y)*(b.X-a.X)/(b.Y-a.Y))
				}
			}
			sort.Float64s(xs)
			for k := 0; k+1 < len(xs); k += 2 {
				i0 := int(math.Ceil((xs[k]-g.origin.X)/cs - 0.5))
				i1 := int(math.Floor((xs[k+1]-g.origin.X)/cs - 0.5))
				for i := max(0, i0); i <= min(g.nx-1, i1); i++ {
					claim(j*g.nx+i, pi)
				}
			}
		}
		// slivers narrower than a cell: make sure their vertices land somewhere
		for _, q := range poly {
			i := int(math.Floor((q.X - g.origin.X) / cs))
			j := int(math.Floor((q.Y - g.origin.Y) / cs))
			if i >= 0 && j >= 0 && i < g.nx && j < g.ny {
				claim(j*g.nx+i, pi)
			}
		}
	}
	th := nb.thick(layer)
	gs := th / nb.rho // square sheet conductance
	center := func(ci int) geom.Pt {
		return geom.Pt{X: g.origin.X + (float64(ci%g.nx)+0.5)*cs, Y: g.origin.Y + (float64(ci/g.nx)+0.5)*cs}
	}
	parent := make([]int, len(g.node))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for j := 0; j < g.ny; j++ {
		for i := 0; i < g.nx; i++ {
			ci := j*g.nx + i
			if owner[ci] < 0 {
				continue
			}
			c := center(ci)
			if i+1 < g.nx && owner[ci+1] == owner[ci] {
				nb.add(Element{Kind: ElZone, Layer: layer, A: c, B: center(ci + 1), Width: cs, AreaMM2: cs * th, n1: g.node[ci], n2: g.node[ci+1], external: nb.external(layer)}, gs)
				parent[find(ci)] = find(ci + 1)
			}
			if j+1 < g.ny && owner[ci+g.nx] == owner[ci] {
				nb.add(Element{Kind: ElZone, Layer: layer, A: c, B: center(ci + g.nx), Width: cs, AreaMM2: cs * th, n1: g.node[ci], n2: g.node[ci+g.nx], external: nb.external(layer)}, gs)
				parent[find(ci)] = find(ci + g.nx)
			}
		}
	}
	// Re-join pieces of the same polygon split by unresolved necks.
	pieces := map[int]map[int][]int{} // polygon -> root -> cells
	for ci, o := range owner {
		if o < 0 {
			continue
		}
		if pieces[o] == nil {
			pieces[o] = map[int][]int{}
		}
		r := find(ci)
		pieces[o][r] = append(pieces[o][r], ci)
	}
	neckW := math.Min(cs, 0.3)
	for _, comps := range pieces {
		if len(comps) < 2 {
			continue
		}
		var groups [][]int
		for _, cells := range comps {
			groups = append(groups, cells)
		}
		sort.Slice(groups, func(a, b int) bool { return len(groups[a]) > len(groups[b]) })
		joined := groups[0]
		for _, grp := range groups[1:] {
			best, ba, bb2 := math.Inf(1), -1, -1
			for _, a := range grp {
				for _, b := range joined {
					if d := center(a).Dist(center(b)); d < best {
						best, ba, bb2 = d, a, b
					}
				}
			}
			if ba >= 0 {
				nb.add(Element{Kind: ElZone, Layer: layer, A: center(ba), B: center(bb2), Width: neckW, AreaMM2: neckW * th, n1: g.node[ba], n2: g.node[bb2], external: nb.external(layer)}, neckW*th/(nb.rho*math.Max(best, cs)))
			}
			joined = append(joined, grp...)
		}
	}
	nb.cells[layer] = g
	return g
}

// connectPadToZone models either a solid pad connection or thermal-relief spokes.
func (nb *netBuilder) connectPadToZone(p *kicad.Pad, pn int, z kicad.Zone, g *cellGrid, th float64) {
	solid := z.SolidConnect
	if solid {
		// every filled cell overlapping the pad
		bb := p.Bounds()
		found := false
		for y := bb.Min.Y + g.size/2; y <= bb.Max.Y+g.size/2; y += g.size {
			for x := bb.Min.X + g.size/2; x <= bb.Max.X+g.size/2; x += g.size {
				if c := g.at(geom.Pt{X: x, Y: y}); c >= 0 {
					nb.add(Element{Kind: ElPadLink, Layer: g.layer, A: p.At, B: geom.Pt{X: x, Y: y}, Width: g.size, AreaMM2: g.size * th, Ref: p.ID(), n1: pn, n2: c, external: nb.external(g.layer)}, th/nb.rho)
					found = true
				}
			}
		}
		if found {
			return
		}
	}
	// Thermal relief: one spoke per direction where copper exists beyond the gap.
	hw, hh := p.W/2, p.H/2
	dirs := []geom.Pt{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}}
	for _, d := range dirs {
		reach := hw
		if d.X == 0 {
			reach = hh
		}
		// rotate direction with the pad
		dd := geom.Transform(d, geom.Pt{}, p.Rot)
		for step := 0.0; step <= 2*g.size; step += g.size / 2 {
			q := p.At.Add(dd.Mul(reach + z.ThermalGap + g.size/2 + step))
			if c := g.at(q); c >= 0 {
				gap := z.ThermalGap + g.size/2
				area := z.SpokeWidth * th
				nb.add(Element{Kind: ElSpoke, Layer: g.layer, A: p.At.Add(dd.Mul(reach)), B: q, Width: z.SpokeWidth, AreaMM2: area, Ref: p.ID(), n1: pn, n2: c, external: nb.external(g.layer)}, area/(nb.rho*gap))
				break
			}
		}
	}
}

// padsOf resolves "J1" / "J1.3" to pads on a net.
func padsOf(b *kicad.Board, spec, net string) []*kicad.Pad {
	ref, num, hasNum := strings.Cut(spec, ".")
	f := b.FootprintByRef(ref)
	if f == nil {
		return nil
	}
	var out []*kicad.Pad
	for _, p := range f.Pads {
		if p.Net != net {
			continue
		}
		if hasNum && p.Number != num {
			continue
		}
		out = append(out, p)
	}
	return out
}

// solveNet solves one net. sources are held at v; sinks map pad -> current leaving the net (A).
func solveNet(b *kicad.Board, net string, v float64, sources []*kicad.Pad, sinks map[*kicad.Pad]float64, opt DCOptions) (*NetResult, error) {
	nb := buildNet(b, net, opt)
	res := &NetResult{Net: net, VoltageV: v, padV: map[string]float64{}, Converged: true}
	if len(sources) == 0 {
		return nil, fmt.Errorf("net %s has no source pads", net)
	}
	for _, s := range sources {
		for _, n := range nb.padNode[s] {
			nb.sys.Fix(n, v)
		}
	}
	for p, i := range sinks {
		layers := nb.padNode[p]
		if len(layers) == 0 {
			continue
		}
		// inject on the first copper layer of the pad
		for _, l := range b.CopperLayers {
			if n, ok := layers[l]; ok {
				nb.sys.Inject(n, -i)
				break
			}
		}
		res.TotalA += i
	}
	x, _, err := nb.sys.Solve(1e-10, 20000)
	if err != nil {
		res.Converged = false
	}
	res.Nodes = nb.sys.N
	for p, layers := range nb.padNode {
		val := math.NaN()
		for _, n := range layers {
			if !math.IsNaN(x[n]) {
				val = x[n]
				break
			}
		}
		res.padV[p.ID()] = val
		if _, isSink := sinks[p]; isSink && math.IsNaN(val) {
			res.Unreached = append(res.Unreached, p.ID())
		}
		if !math.IsNaN(val) {
			res.MaxDropMV = math.Max(res.MaxDropMV, math.Abs(v-val)*1000)
		}
	}
	sort.Strings(res.Unreached)
	for i := range nb.elements {
		e := &nb.elements[i]
		va, vb := x[e.n1], x[e.n2]
		if math.IsNaN(va) || math.IsNaN(vb) {
			continue
		}
		e.CurrentA = math.Abs(va-vb) * e.g
		e.DropMV = math.Abs(va-vb) * 1000
		e.PowerW = e.CurrentA * e.CurrentA / e.g
		if e.AreaMM2 > 0 {
			e.JAmm2 = e.CurrentA / e.AreaMM2
		}
		if e.Kind != ElZone {
			e.RiseC = ipcRise(e.CurrentA, e.AreaMM2, e.external)
			e.LimitA = ipcAmpacity(10, e.AreaMM2, e.external)
		} else if e.JAmm2 > res.ZoneCellJ {
			res.ZoneCellJ = e.JAmm2
		}
		res.CopperW += e.PowerW
	}
	res.all = nb.elements
	// keep the worst non-zone elements for the report
	var cand []Element
	for _, e := range nb.elements {
		if e.Kind != ElZone && e.CurrentA > 1e-6 {
			cand = append(cand, e)
		}
	}
	sort.Slice(cand, func(i, j int) bool { return cand[i].JAmm2 > cand[j].JAmm2 })
	if len(cand) > 25 {
		cand = cand[:25]
	}
	res.Elements = cand
	return res, nil
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
