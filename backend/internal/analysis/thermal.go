package analysis

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/geom"
	"boardcheck/internal/kicad"
	"boardcheck/internal/sim"
	"boardcheck/internal/stm32sim"
)

// Thermal material constants (SI).
const (
	kCu    = 390.0 // W/m·K
	kFR4xy = 0.8   // in-plane, glass weave
	kFR4z  = 0.3   // through-plane
)

// A module plugged into female headers, seen from the board. Its heat reaches the board through the pins
// and the air gap; the rest leaves from its own top side.
const (
	// One 0.64 mm brass pin over ~11 mm conducts ~4 mW/K. The spring contact is in series: by
	// Wiedemann-Franz a 10 mΩ contact alone is ~0.8 mW/K. 1.5 lies between a poor and an ideal contact;
	// over that range the board below changes by a few °C, the module by tens.
	socketPinWK = 1.5e-3
	socketGapH  = 8.0 // W/m²K across ~8.5 mm: still air (~3) + radiation (~5)
)

// HeatSource is a dissipating part.
type HeatSource struct {
	Ref      string  `json:"ref"`
	PowerW   float64 `json:"powerW"`
	Basis    string  `json:"basis"` // how the power was obtained (English)
	BasisMsg *Msg    `json:"basisMsg,omitempty"`
	Layer    string  `json:"layer"`
	ThetaJB  float64 `json:"thetaJB"`
	MaxTempC float64 `json:"maxTempC"`
	Assumed  bool    `json:"assumed,omitempty"`
	Socketed bool    `json:"socketed,omitempty"` // plugged into headers, not soldered to the board
	rect     geom.Rect
	pins     []geom.Pt // of a socketed module
}

// PartTemp is the predicted temperature of one part.
type PartTemp struct {
	Ref       string  `json:"ref"`
	PowerW    float64 `json:"powerW"`
	BoardC    float64 `json:"boardC"`    // PCB under the part
	JunctionC float64 `json:"junctionC"` // board + P*θJB
	MaxTempC  float64 `json:"maxTempC"`
	MarginC   float64 `json:"marginC"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Socketed  bool    `json:"socketed,omitempty"` // junctionC starts from the module's own temperature
	Assumed   bool    `json:"-"`
	Basis     string  `json:"basis"`
	BasisMsg  *Msg    `json:"basisMsg,omitempty"`
}

func (s *HeatSource) setBasis(code string, a Args) {
	s.Basis = msgText(code, a)
	s.BasisMsg = &Msg{Code: code, Args: a}
}

// Temp is a temperature cell; NaN (outside the board) is encoded as JSON null.
type Temp float32

func (t Temp) MarshalJSON() ([]byte, error) {
	f := float64(t)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatFloat(f, 'f', -1, 32)), nil
}

func (t *Temp) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*t = Temp(math.NaN())
		return nil
	}
	f, err := strconv.ParseFloat(string(b), 32)
	*t = Temp(f)
	return err
}

// ThermalMap is a per-layer temperature raster for the UI heat map.
type ThermalMap struct {
	Layer string   `json:"layer"`
	Temps [][]Temp `json:"temps"` // [row][col], null outside the outline
}

// ThermalResult is the steady-state solution.
type ThermalResult struct {
	AmbientC  float64      `json:"ambientC"`
	HConv     float64      `json:"hConv"` // W/m²K per face
	CellMM    float64      `json:"cellMm"`
	Origin    geom.Pt      `json:"origin"`
	Cols      int          `json:"cols"`
	Rows      int          `json:"rows"`
	Maps      []ThermalMap `json:"maps"`
	MaxC      float64      `json:"maxC"`
	MaxAt     geom.Pt      `json:"maxAt"`
	TotalW    float64      `json:"totalW"`
	CopperW   float64      `json:"copperW"`
	Parts     []PartTemp   `json:"parts"`
	Sources   []HeatSource `json:"sources"`
	Converged bool         `json:"converged"`
}

// hConvection returns a combined convection+radiation coefficient per face.
func hConvection(airflow float64) float64 {
	h := 10.0 // natural convection + radiation for a small horizontal board
	if airflow > 0 {
		h = 10.45 - airflow + 10*math.Sqrt(airflow)
		h = math.Max(h, 10)
	}
	return h
}

// defaultThermal returns θJB (°C/W) and max temperature for a part.
func defaultThermal(f *kicad.Footprint) (float64, float64) {
	lib := strings.ToUpper(f.Lib)
	pfx := bom.Prefix(f.Ref)
	maxT := 85.0
	switch pfx {
	case "R":
		maxT = 155
	case "C":
		maxT = 105
		if strings.Contains(lib, "ELEC") || strings.Contains(lib, "CP_") {
			maxT = 85
		}
	case "D", "LED":
		maxT = 125
		if strings.Contains(lib, "LED") {
			maxT = 85
		}
	case "U", "IC", "Q", "A", "MOD":
		maxT = 125
		if isMCUBoard(f) {
			maxT = 105
		} else if c, ok := stm32sim.FindChip(f.Value); ok && !strings.HasSuffix(c.Name, "7") && !strings.HasSuffix(c.Name, "3") {
			maxT = 105 // junction limit of temperature grade 6; grades 7 and 3 allow at least 125
		}
	case "J", "P", "CN":
		maxT = 105
	case "L", "FB":
		maxT = 125
	}
	theta := 40.0
	switch {
	case strings.Contains(lib, "TO-263") || strings.Contains(lib, "TO-252") || strings.Contains(lib, "DPAK") || strings.Contains(lib, "POWERPAD") || epRe.MatchString(lib) || strings.Contains(lib, "QFN") || strings.Contains(lib, "HTSSOP"):
		theta = 8
	case strings.Contains(lib, "SOT-223"):
		theta = 15
	case strings.Contains(lib, "TO-220"):
		theta = 5
	case strings.Contains(lib, "SOIC") || strings.Contains(lib, "SO-8") || strings.Contains(lib, "TSSOP"):
		theta = 45
	case strings.Contains(lib, "SOT-23") || strings.Contains(lib, "SOT-5") || strings.Contains(lib, "SC-70"):
		theta = 80
	case strings.Contains(lib, "ESP32") || strings.Contains(lib, "MODULE") || isMCUBoard(f):
		theta = 12
	case pfx == "R" || pfx == "C" || pfx == "L":
		theta = 20
	}
	return theta, maxT
}

var socketRe = regexp.MustCompile(`(?i)plug(s|ged)\s+in|female\s+(pin\s+)?header|pin[\s_]?socket`)

// notSocketRe matches text that says the opposite.
var notSocketRe = regexp.MustCompile(`(?i)(\bnot|\bnever|n't)\s+(be\s+)?plug|\bno\s+(female\s+header|pin[\s_]?socket|socket)|without\s+(a\s+)?(female\s+header|pin[\s_]?socket|socket)|(?:^|[^t]\s)solder(ed)?\s+(directly|flat|down)|castellated`)

// epRe matches KiCad's mark for an exposed thermal pad, as in "HTSSOP-16-1EP_…".
var epRe = regexp.MustCompile(`(^|[-_\d])EP($|[-_\d])`)

// isSocketed reports whether f is a module that plugs into female headers: its text says so, or its 3D
// model is made of pin sockets.
func isSocketed(f *kicad.Footprint) bool {
	switch bom.Prefix(f.Ref) {
	case "U", "A", "M", "MOD":
	default:
		return false
	}
	pins := 0
	for _, p := range f.Pads {
		if p.Kind == "thru_hole" {
			pins++
		}
	}
	notes := strings.Join(f.Notes, "\n")
	return pins >= 4 && !notSocketRe.MatchString(notes) && socketRe.MatchString(f.Lib+"\n"+notes+"\n"+strings.Join(f.Models, "\n"))
}

type thermalGrid struct {
	origin geom.Pt
	cs     float64 // mm
	nx, ny int
	layers []string
	inside []bool      // cell inside board outline
	cuFrac [][]float64 // [layer][cell] copper coverage 0..1
	viaCu  []float64   // [cell] via barrel copper area (mm²) through the board
}

func (g *thermalGrid) idx(p geom.Pt) int {
	i := int(math.Floor((p.X - g.origin.X) / g.cs))
	j := int(math.Floor((p.Y - g.origin.Y) / g.cs))
	if i < 0 || j < 0 || i >= g.nx || j >= g.ny {
		return -1
	}
	return j*g.nx + i
}

func (g *thermalGrid) center(c int) geom.Pt {
	return geom.Pt{X: g.origin.X + (float64(c%g.nx)+0.5)*g.cs, Y: g.origin.Y + (float64(c/g.nx)+0.5)*g.cs}
}

// stamp deposits a copper area into coverage by supersampling a shape.
func (g *thermalGrid) stampRect(li int, r geom.Rect, frac float64) {
	for y := r.Min.Y; y < r.Max.Y; y += g.cs / 4 {
		for x := r.Min.X; x < r.Max.X; x += g.cs / 4 {
			if c := g.idx(geom.Pt{X: x, Y: y}); c >= 0 {
				g.cuFrac[li][c] += frac / 16
			}
		}
	}
}

func buildThermalGrid(b *kicad.Board, platingMM float64, maxCells int) *thermalGrid {
	bb := b.BBox
	cs := math.Max(0.25, math.Sqrt(bb.Area()/float64(maxCells)))
	g := &thermalGrid{origin: bb.Min, cs: cs, nx: int(math.Ceil(bb.W()/cs)) + 1, ny: int(math.Ceil(bb.H()/cs)) + 1, layers: b.CopperLayers}
	n := g.nx * g.ny
	g.inside = make([]bool, n)
	// outline -> polygon via ordered segment chaining; fall back to bbox
	poly := chainOutline(b.Outline)
	for c := 0; c < n; c++ {
		p := g.center(c)
		if len(poly) >= 3 {
			g.inside[c] = geom.InPoly(p, poly)
		} else {
			g.inside[c] = bb.Contains(p)
		}
	}
	g.cuFrac = make([][]float64, len(b.CopperLayers))
	for li := range g.cuFrac {
		g.cuFrac[li] = make([]float64, n)
	}
	g.viaCu = make([]float64, n)
	li := map[string]int{}
	for i, l := range b.CopperLayers {
		li[l] = i
	}
	// zone fills: test each sub-sample against polygons
	for _, z := range b.Zones {
		for layer, polys := range z.Filled {
			l, ok := li[layer]
			if !ok {
				continue
			}
			for _, poly := range polys {
				pb := geom.EmptyRect()
				for _, q := range poly {
					pb = pb.Add(q)
				}
				for y := pb.Min.Y + g.cs/4; y < pb.Max.Y; y += g.cs / 2 {
					for x := pb.Min.X + g.cs/4; x < pb.Max.X; x += g.cs / 2 {
						p := geom.Pt{X: x, Y: y}
						if c := g.idx(p); c >= 0 && geom.InPoly(p, poly) {
							g.cuFrac[l][c] += 0.25
						}
					}
				}
			}
		}
	}
	// tracks: deposit area along the length
	for _, t := range b.Tracks {
		l, ok := li[t.Layer]
		if !ok {
			continue
		}
		L := t.A.Dist(t.B)
		steps := int(math.Ceil(L/(g.cs/2))) + 1
		a := t.Width * L / float64(steps) / (g.cs * g.cs)
		for s := 0; s < steps; s++ {
			p := t.A.Add(t.B.Sub(t.A).Mul((float64(s) + 0.5) / float64(steps)))
			if c := g.idx(p); c >= 0 {
				g.cuFrac[l][c] += a
			}
		}
	}
	// pads
	for _, p := range b.Pads() {
		for _, layer := range p.Layers {
			if l, ok := li[layer]; ok {
				g.stampRect(l, p.Bounds(), 1)
			}
		}
		if p.Drill > 0 && p.Kind == "thru_hole" {
			if c := g.idx(p.At); c >= 0 {
				g.viaCu[c] += math.Pi * p.Drill * platingMM
			}
		}
	}
	for _, v := range b.Vias {
		if c := g.idx(v.At); c >= 0 {
			g.viaCu[c] += math.Pi * v.Drill * platingMM
		}
	}
	for l := range g.cuFrac {
		for c := range g.cuFrac[l] {
			g.cuFrac[l][c] = math.Min(1, g.cuFrac[l][c])
		}
	}
	return g
}

// chainOutline orders Edge.Cuts segments into the largest closed polygon.
func chainOutline(segs []geom.Seg) []geom.Pt {
	if len(segs) == 0 {
		return nil
	}
	used := make([]bool, len(segs))
	var best []geom.Pt
	bestArea := 0.0
	for start := range segs {
		if used[start] {
			continue
		}
		used[start] = true
		poly := []geom.Pt{segs[start].A, segs[start].B}
		for {
			end := poly[len(poly)-1]
			found := false
			for i, s := range segs {
				if used[i] {
					continue
				}
				if s.A.Near(end, 0.01) {
					poly = append(poly, s.B)
				} else if s.B.Near(end, 0.01) {
					poly = append(poly, s.A)
				} else {
					continue
				}
				used[i] = true
				found = true
				break
			}
			if !found {
				break
			}
		}
		if a := math.Abs(geom.PolyArea(poly)); a > bestArea {
			best, bestArea = poly, a
		}
	}
	return best
}

// SolveThermal runs the steady-state conduction/convection model.
func SolveThermal(b *kicad.Board, sources []HeatSource, copperHeat []Element, ambient, airflow, platingUm float64, maxCells int) *ThermalResult {
	g := buildThermalGrid(b, platingUm/1000, maxCells)
	nL := len(g.layers)
	n := g.nx * g.ny
	sys := sim.NewSystem(nL * n)
	id := func(l, c int) int { return l*n + c }
	csM := g.cs / 1000
	h := hConvection(airflow)
	dielectric := b.Thickness / math.Max(1, float64(nL-1)) // mm between copper layers
	fr4Share := b.Thickness / float64(nL)
	for l, layer := range g.layers {
		tCu := b.CopperThick[layer] / 1000
		if tCu == 0 {
			tCu = 35e-6
		}
		for c := 0; c < n; c++ {
			if !g.inside[c] {
				continue
			}
			kt := func(cc int) float64 { return kCu*tCu*g.cuFrac[l][cc] + kFR4xy*fr4Share/1000 }
			i, j := c%g.nx, c/g.nx
			if i+1 < g.nx && g.inside[c+1] {
				sys.Conductance(id(l, c), id(l, c+1), harmonic(kt(c), kt(c+1)))
			}
			if j+1 < g.ny && g.inside[c+g.nx] {
				sys.Conductance(id(l, c), id(l, c+g.nx), harmonic(kt(c), kt(c+g.nx)))
			}
			if l == 0 || l == nL-1 {
				sys.ToGround(id(l, c), h*csM*csM)
			}
			if l+1 < nL {
				a := csM * csM
				gz := kFR4z * a / (dielectric / 1000)
				gz += kCu * (g.viaCu[c] * 1e-6) / (dielectric / 1000)
				sys.Conductance(id(l, c), id(l+1, c), gz)
			}
		}
	}
	// Single-layer boards: the only layer convects from both faces.
	if nL == 1 {
		for c := 0; c < n; c++ {
			if g.inside[c] {
				sys.ToGround(id(0, c), h*csM*csM)
			}
		}
	}
	res := &ThermalResult{AmbientC: ambient, HConv: h, CellMM: g.cs, Origin: g.origin, Cols: g.nx, Rows: g.ny, Converged: true}
	li := map[string]int{}
	for i, l := range g.layers {
		li[l] = i
	}
	socketNode := map[int]int{} // source index → node of a plugged-in module
	// Component heat: spread over the cells under its body on its side.
	for i := range sources {
		s := &sources[i]
		if s.PowerW <= 0 {
			continue
		}
		l := 0
		if s.Layer == "B.Cu" {
			l = nL - 1
		}
		var cells []int
		r := s.rect
		for y := r.Min.Y + g.cs/2; y <= r.Max.Y; y += g.cs {
			for x := r.Min.X + g.cs/2; x <= r.Max.X; x += g.cs {
				if c := g.idx(geom.Pt{X: x, Y: y}); c >= 0 && g.inside[c] {
					cells = append(cells, c)
				}
			}
		}
		if len(cells) == 0 {
			if c := g.idx(r.Center()); c >= 0 {
				cells = []int{c}
			}
		}
		res.TotalW += s.PowerW
		if s.Socketed {
			node := sys.AddNode()
			socketNode[i] = node
			area := r.Area() * 1e-6
			sys.ToGround(node, h*area)
			for _, c := range cells {
				sys.Conductance(node, id(l, c), socketGapH*area/float64(len(cells)))
			}
			for _, p := range s.pins {
				if c := g.idx(p); c >= 0 && g.inside[c] {
					sys.Conductance(node, id(l, c), socketPinWK)
				}
			}
			sys.Inject(node, s.PowerW)
			continue
		}
		for _, c := range cells {
			sys.Inject(id(l, c), s.PowerW/float64(len(cells)))
		}
	}
	// Joule heating of copper conductors.
	for _, e := range copperHeat {
		if e.PowerW <= 0 {
			continue
		}
		l, ok := li[e.Layer]
		if !ok {
			l = 0
		}
		// Spread over the conductor's whole length: a long track heats all the cells it crosses.
		steps := int(math.Ceil(e.A.Dist(e.B)/(g.cs/2))) + 1
		var cells []int
		for k := 0; k < steps; k++ {
			p := e.A.Add(e.B.Sub(e.A).Mul((float64(k) + 0.5) / float64(steps)))
			if c := g.idx(p); c >= 0 && g.inside[c] {
				cells = append(cells, c)
			}
		}
		for _, c := range cells {
			sys.Inject(id(l, c), e.PowerW/float64(len(cells)))
		}
		if len(cells) > 0 {
			res.CopperW += e.PowerW
		}
	}
	res.TotalW += res.CopperW
	x, _, err := sys.Solve(1e-9, 50000)
	if err != nil {
		res.Converged = false
	}
	res.MaxC = ambient
	for l, layer := range g.layers {
		m := ThermalMap{Layer: layer, Temps: make([][]Temp, g.ny)}
		for j := 0; j < g.ny; j++ {
			row := make([]Temp, g.nx)
			for i := 0; i < g.nx; i++ {
				c := j*g.nx + i
				v := x[id(l, c)]
				if !g.inside[c] || math.IsNaN(v) {
					row[i] = Temp(math.NaN())
					continue
				}
				t := ambient + v
				row[i] = Temp(math.Round(t*100) / 100)
				if t > res.MaxC {
					res.MaxC = t
					res.MaxAt = g.center(c)
				}
			}
			m.Temps[j] = row
		}
		res.Maps = append(res.Maps, m)
	}
	// Part temperatures
	for i, s := range sources {
		l := 0
		if s.Layer == "B.Cu" {
			l = nL - 1
		}
		tb := ambient
		cnt := 0
		sum := 0.0
		for y := s.rect.Min.Y + g.cs/2; y <= s.rect.Max.Y; y += g.cs {
			for xx := s.rect.Min.X + g.cs/2; xx <= s.rect.Max.X; xx += g.cs {
				if c := g.idx(geom.Pt{X: xx, Y: y}); c >= 0 && g.inside[c] && !math.IsNaN(x[id(l, c)]) {
					sum += x[id(l, c)]
					cnt++
				}
			}
		}
		if cnt > 0 {
			tb = ambient + sum/float64(cnt)
		} else if c := g.idx(s.rect.Center()); c >= 0 && !math.IsNaN(x[id(l, c)]) {
			tb = ambient + x[id(l, c)]
		}
		tj := tb + s.PowerW*s.ThetaJB
		if node, ok := socketNode[i]; ok {
			tj = ambient + x[node] + s.PowerW*s.ThetaJB
		}
		ctr := s.rect.Center()
		res.Parts = append(res.Parts, PartTemp{Ref: s.Ref, PowerW: round(s.PowerW, 4), BoardC: round(tb, 2), JunctionC: round(tj, 2), MaxTempC: s.MaxTempC, MarginC: round(s.MaxTempC-tj, 2), X: ctr.X, Y: ctr.Y, Socketed: s.Socketed, Assumed: s.Assumed, Basis: s.Basis, BasisMsg: s.BasisMsg})
	}
	sort.Slice(res.Parts, func(i, j int) bool { return res.Parts[i].MarginC < res.Parts[j].MarginC })
	res.Sources = sources
	res.MaxC = round(res.MaxC, 2)
	return res
}

// tempAt looks up the solved board temperature; outside the board it is ambient.
func (r *ThermalResult) tempAt() func(string, geom.Pt) float64 {
	li := map[string]int{}
	for i, m := range r.Maps {
		li[m.Layer] = i
	}
	return func(layer string, p geom.Pt) float64 {
		i, j := int(math.Floor((p.X-r.Origin.X)/r.CellMM)), int(math.Floor((p.Y-r.Origin.Y)/r.CellMM))
		if len(r.Maps) == 0 || i < 0 || j < 0 || i >= r.Cols || j >= r.Rows {
			return r.AmbientC
		}
		if t := float64(r.Maps[li[layer]].Temps[j][i]); !math.IsNaN(t) {
			return t
		}
		return r.AmbientC
	}
}

func harmonic(a, b float64) float64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	return 2 * a * b / (a + b)
}

func round(v float64, d int) float64 {
	p := math.Pow10(d)
	return math.Round(v*p) / p
}
