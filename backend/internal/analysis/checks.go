package analysis

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/geom"
	"boardcheck/internal/gerber"
	"boardcheck/internal/kicad"
)

// Severity levels.
const (
	SevError   = "error"
	SevWarning = "warning"
	SevInfo    = "info"
)

// Finding is one actionable issue.
type Finding struct {
	ID       string   `json:"id"`
	Code     string   `json:"code"` // message code, translated by the UI (see messages.go)
	Args     Args     `json:"args,omitempty"`
	Category string   `json:"category"` // bom, fab, dfm, power, thermal, current
	Severity string   `json:"severity"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail"`
	Fix      string   `json:"fix,omitempty"`
	Refs     []string `json:"refs,omitempty"`
	X        *float64 `json:"x,omitempty"`
	Y        *float64 `json:"y,omitempty"`
	Layer    string   `json:"layer,omitempty"`
	Value    float64  `json:"value,omitempty"`
	Limit    float64  `json:"limit,omitempty"`
}

func at(x, y float64) (*float64, *float64) { return &x, &y }

// FabProfile is a manufacturer capability set (mm).
type FabProfile struct {
	Name          string  `json:"name"`
	MinTrack      float64 `json:"minTrack"`
	MinSpace      float64 `json:"minSpace"`
	MinDrill      float64 `json:"minDrill"`
	MinAnnular    float64 `json:"minAnnular"`
	MinHoleToEdge float64 `json:"minHoleToEdge"`
	MinCopperEdge float64 `json:"minCopperToEdge"`
	MaxAspect     float64 `json:"maxAspect"`
}

var FabProfiles = map[string]FabProfile{
	"jlcpcb-standard": {"JLCPCB standard 2L", 0.127, 0.127, 0.3, 0.1, 0.5, 0.3, 10},
	"pcbway-standard": {"PCBWay standard", 0.1, 0.1, 0.2, 0.15, 0.4, 0.25, 10},
	"oshpark-2layer":  {"OSH Park 2-layer", 0.152, 0.152, 0.254, 0.127, 0.381, 0.381, 8},
	"conservative":    {"Conservative (any fab)", 0.2, 0.2, 0.4, 0.2, 0.6, 0.5, 6},
}

// ---------------- BOM vs PCB ----------------

// BOMSummary is shown in the UI.
type BOMSummary struct {
	Lines        int      `json:"lines"`
	Placed       int      `json:"placed"`
	DNP          int      `json:"dnp"`
	MissingInBOM []string `json:"missingInBom,omitempty"`
	MissingOnPCB []string `json:"missingOnPcb,omitempty"`
	Mismatched   []string `json:"mismatched,omitempty"`
	NoMPN        int      `json:"noMpn"`
}

func checkBOM(b *kicad.Board, bm *bom.BOM) ([]Finding, *BOMSummary) {
	var fs []Finding
	sum := &BOMSummary{Lines: len(bm.Lines)}
	byRef := bm.ByRef()
	pcbRefs := map[string]*kicad.Footprint{}
	for _, f := range b.Footprints {
		if f.Ref == "" || strings.HasPrefix(f.Ref, "#") || strings.Contains(f.Ref, "*") {
			continue
		}
		pcbRefs[f.Ref] = f
		if f.ExcludeBOM || len(f.Pads) == 0 {
			continue
		}
		if f.Lib != "" && (strings.HasPrefix(f.Lib, "MountingHole") || strings.HasPrefix(f.Lib, "TestPoint") || strings.HasPrefix(f.Lib, "Fiducial")) {
			continue
		}
		if _, ok := byRef[f.Ref]; !ok {
			sum.MissingInBOM = append(sum.MissingInBOM, f.Ref)
		}
	}
	for _, l := range bm.Lines {
		f := pcbRefs[l.Ref]
		if l.DNP {
			sum.DNP++
		} else {
			sum.Placed++
		}
		if l.MPN == "" && l.LCSC == "" && !l.DNP {
			sum.NoMPN++
		}
		if f == nil {
			sum.MissingOnPCB = append(sum.MissingOnPCB, l.Ref)
			continue
		}
		if l.Value != "" && f.Value != "" && normVal(l.Value) != normVal(f.Value) {
			sum.Mismatched = append(sum.Mismatched, l.Ref)
			fd := newFinding("bom.value."+l.Ref, "bom.value", "bom", SevWarning, Args{"ref": l.Ref, "bom": l.Value, "pcb": f.Value})
			fd.Refs = []string{l.Ref}
			fs = append(fs, fd)
		}
		if l.Footprint != "" && f.Lib != "" && !sameFootprint(l.Footprint, f.Lib) {
			fd := newFinding("bom.fp."+l.Ref, "bom.fp", "bom", SevError, Args{"ref": l.Ref, "bom": l.Footprint, "pcb": f.Lib})
			fd.Refs = []string{l.Ref}
			fs = append(fs, fd)
		}
		// Polarised / voltage-rated parts
	}
	sort.Strings(sum.MissingInBOM)
	sort.Strings(sum.MissingOnPCB)
	if len(sum.MissingInBOM) > 0 {
		fd := newFinding("bom.missing_in_bom", "bom.missing_in_bom", "bom", SevError, Args{"n": fi(len(sum.MissingInBOM)), "list": list(sum.MissingInBOM)})
		fd.Refs = sum.MissingInBOM
		fs = append(fs, fd)
	}
	if len(sum.MissingOnPCB) > 0 {
		fd := newFinding("bom.missing_on_pcb", "bom.missing_on_pcb", "bom", SevError, Args{"n": fi(len(sum.MissingOnPCB)), "list": list(sum.MissingOnPCB)})
		fd.Refs = sum.MissingOnPCB
		fs = append(fs, fd)
	}
	if sum.NoMPN > 0 {
		fs = append(fs, newFinding("bom.no_mpn", "bom.no_mpn", "bom", SevInfo, Args{"n": fi(sum.NoMPN)}))
	}
	for _, w := range bm.Warnings {
		fs = append(fs, newFinding("bom.parse."+w, "bom.consistency", "bom", SevWarning, Args{"msg": w}))
	}
	return fs, sum
}

// checkBOMStandalone checks a BOM on its own (no PCB to compare with).
func checkBOMStandalone(bm *bom.BOM) ([]Finding, *BOMSummary) {
	var fs []Finding
	sum := &BOMSummary{Lines: len(bm.Lines)}
	for _, l := range bm.Lines {
		if l.DNP {
			sum.DNP++
		} else {
			sum.Placed++
		}
		if l.MPN == "" && l.LCSC == "" && !l.DNP {
			sum.NoMPN++
		}
	}
	if sum.NoMPN > 0 {
		fs = append(fs, newFinding("bom.no_mpn", "bom.no_mpn", "bom", SevInfo, Args{"n": fi(sum.NoMPN)}))
	}
	for _, w := range bm.Warnings {
		fs = append(fs, newFinding("bom.parse."+w, "bom.consistency", "bom", SevWarning, Args{"msg": w}))
	}
	return fs, sum
}

func normVal(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "ω", "")
	s = strings.ReplaceAll(s, "ohm", "")
	s = strings.ReplaceAll(s, "µ", "u")
	return s
}

func sameFootprint(a, b string) bool {
	strip := func(s string) string {
		if i := strings.LastIndex(s, ":"); i >= 0 {
			s = s[i+1:]
		}
		return strings.ToLower(s)
	}
	return strip(a) == strip(b)
}

// ---------------- Gerber vs PCB ----------------

// FabSummary describes the fabrication package.
type FabSummary struct {
	Layers       []*gerber.Layer `json:"layers"`
	Job          *gerber.Job     `json:"job,omitempty"`
	CopperLayers int             `json:"copperLayers"`
	OutlineW     float64         `json:"outlineW"`
	OutlineH     float64         `json:"outlineH"`
	PlatedHoles  int             `json:"platedHoles"`
	NPTHHoles    int             `json:"npthHoles"`
	Skipped      []string        `json:"skipped,omitempty"`
}

// checkGerber checks the fab package on its own and, when b is non-nil, against the PCB.
func checkGerber(b *kicad.Board, pkg *gerber.Package, fab FabProfile) ([]Finding, *FabSummary) {
	var fs []Finding
	sum := &FabSummary{Layers: pkg.Layers, Job: pkg.Job, Skipped: pkg.Skipped}
	cu := pkg.ByKind(gerber.KindCopper, "")
	sum.CopperLayers = len(cu)
	need := func(kind, side, what string, sev string) {
		if len(pkg.ByKind(kind, side)) == 0 {
			fs = append(fs, newFinding("fab.missing."+kind+side, what, "fab", sev, nil))
		}
	}
	need(gerber.KindCopper, gerber.SideTop, "fab.missing.top_cu", SevError)
	need(gerber.KindProfile, "", "fab.missing.outline", SevError)
	need(gerber.KindMask, gerber.SideTop, "fab.missing.top_mask", SevError)
	multiLayer := len(cu) > 1 || pkg.Job != nil && pkg.Job.LayerNumber > 1
	if b != nil {
		multiLayer = len(b.CopperLayers) > 1
	}
	if multiLayer {
		need(gerber.KindCopper, gerber.SideBottom, "fab.missing.bot_cu", SevError)
		need(gerber.KindMask, gerber.SideBottom, "fab.missing.bot_mask", SevWarning)
	}
	drills := pkg.ByKind(gerber.KindDrill, "")
	needsDrill := false
	if b != nil {
		needsDrill = len(b.Vias) > 0
		for _, p := range b.Pads() {
			needsDrill = needsDrill || p.Kind == "thru_hole"
		}
	} else {
		// without the PCB: vias or through-hole pads flashed on copper mean holes are needed
		for _, l := range cu {
			needsDrill = needsDrill || l.FlashByFn["ViaPad"] > 0 || l.FlashByFn["ComponentPad"] > 0 || l.Side == gerber.SideBottom && l.Flashes > 0
		}
	}
	if needsDrill && len(drills) == 0 {
		fs = append(fs, newFinding("fab.missing.drill", "fab.missing.drill", "fab", SevError, nil))
	}
	// Copper count vs PCB
	if b != nil && len(cu) > 0 && len(cu) != len(b.CopperLayers) {
		fs = append(fs, newFinding("fab.layercount", "fab.layercount", "fab", SevError, Args{"pcb": fi(len(b.CopperLayers)), "gbr": fi(len(cu))}))
	}
	// Duplicate content (e.g. every layer plotted with the same 'plot on all layers' content)
	bySig := map[string][]string{}
	for _, l := range pkg.Layers {
		if l.Kind == gerber.KindDrill {
			continue
		}
		sig := fmt.Sprintf("%d/%d/%d/%.3f", l.Flashes, l.Draws, l.Regions, l.DrawLength)
		bySig[sig] = append(bySig[sig], l.File)
	}
	for _, files := range bySig {
		if len(files) >= 3 {
			sort.Strings(files)
			fs = append(fs, newFinding("fab.duplicate."+files[0], "fab.duplicate", "fab", SevError, Args{"n": fi(len(files)), "list": list(files)}))
		}
	}
	// Outline size vs PCB
	if prof := pkg.ByKind(gerber.KindProfile, ""); len(prof) > 0 && prof[0].BBox != nil {
		bx := prof[0].BBox
		w, h := bx.W()-prof[0].MinDrawW, bx.H()-prof[0].MinDrawW
		sum.OutlineW, sum.OutlineH = round(w, 3), round(h, 3)
		if b != nil && (math.Abs(w-b.BBox.W()) > 0.2 || math.Abs(h-b.BBox.H()) > 0.2) {
			fs = append(fs, newFinding("fab.outline", "fab.outline", "fab", SevError, Args{"gw": fm(w, 2), "gh": fm(h, 2), "pw": fm(b.BBox.W(), 2), "ph": fm(b.BBox.H(), 2)}))
		}
	}
	// Pad counts vs PCB (Gerber X2 attributes allow comparing pads and vias)
	for _, l := range cu {
		if v, ok := l.FlashByFn["ViaPad"]; ok && b != nil && v != len(b.Vias) {
			pcbVia := len(b.Vias)
			fs = append(fs, newFinding("fab.vias."+l.File, "fab.vias", "fab", SevError, Args{"file": l.File, "gbr": fi(v), "pcb": fi(pcbVia)}))
		}
		if l.MinDrawW > 0 && l.MinDrawW+1e-6 < fab.MinTrack {
			fd := newFinding("fab.minline."+l.File, "fab.minline", "dfm", SevError, Args{"file": l.File, "w": fm(l.MinDrawW, 3), "fab": fab.Name, "min": fm(fab.MinTrack, 3)})
			fd.Value, fd.Limit = l.MinDrawW, fab.MinTrack
			fs = append(fs, fd)
		}
	}
	// Drill vs PCB
	pcbPTH, pcbNPTH := 0, 0
	if b != nil {
		pcbPTH = len(b.Vias)
		for _, p := range b.Pads() {
			switch p.Kind {
			case "thru_hole":
				pcbPTH++
			case "np_thru_hole":
				pcbNPTH++
			}
		}
	}
	for _, d := range drills {
		if d.Plated == nil || *d.Plated {
			sum.PlatedHoles += d.Hits
		} else {
			sum.NPTHHoles += d.Hits
		}
		for _, t := range d.Tools {
			if t.Diameter+1e-6 < fab.MinDrill {
				fd := newFinding("fab.drill."+d.File+t.Name, "fab.drill", "dfm", SevError, Args{"file": d.File, "tool": t.Name, "d": fm(t.Diameter, 3), "n": fi(t.Hits), "fab": fab.Name, "min": fm(fab.MinDrill, 3)})
				fd.Value, fd.Limit = t.Diameter, fab.MinDrill
				fs = append(fs, fd)
			}
		}
	}
	if len(drills) > 0 && b != nil {
		if sum.PlatedHoles != pcbPTH {
			fs = append(fs, newFinding("fab.pthcount", "fab.pthcount", "fab", SevError, Args{"gbr": fi(sum.PlatedHoles), "pcb": fi(pcbPTH)}))
		}
		if sum.NPTHHoles != pcbNPTH && sum.NPTHHoles+sum.PlatedHoles != pcbPTH+pcbNPTH {
			fs = append(fs, newFinding("fab.npthcount", "fab.npthcount", "fab", SevWarning, Args{"gbr": fi(sum.NPTHHoles), "pcb": fi(pcbNPTH)}))
		}
	}
	// Job file rules vs fab capability
	if pkg.Job != nil {
		for _, r := range pkg.Job.Rules {
			if r.MinLineWidth > 0 && r.MinLineWidth+1e-6 < fab.MinTrack {
				fs = append(fs, newFinding("fab.job.minline", "fab.job.minline", "dfm", SevWarning, Args{"v": fm(r.MinLineWidth, 3), "fab": fab.Name, "min": fm(fab.MinTrack, 3)}))
			}
			if r.TrackToTrack > 0 && r.TrackToTrack+1e-6 < fab.MinSpace {
				fs = append(fs, newFinding("fab.job.space", "fab.job.space", "dfm", SevWarning, Args{"v": fm(r.TrackToTrack, 3), "fab": fab.Name, "min": fm(fab.MinSpace, 3)}))
			}
		}
		if b != nil && pkg.Job.BoardThickness > 0 && math.Abs(pkg.Job.BoardThickness-b.Thickness) > 0.01 {
			fs = append(fs, newFinding("fab.job.thickness", "fab.job.thickness", "fab", SevWarning, Args{"job": fm(pkg.Job.BoardThickness, 2), "pcb": fm(b.Thickness, 2)}))
		}
	}
	return fs, sum
}

// ---------------- DFM directly on the PCB ----------------

func checkDFM(b *kicad.Board, fab FabProfile) []Finding {
	var fs []Finding
	minTrack := math.Inf(1)
	var minAt kicad.Track
	for _, t := range b.Tracks {
		if t.Width < minTrack {
			minTrack, minAt = t.Width, t
		}
	}
	if minTrack+1e-6 < fab.MinTrack {
		x, y := at(minAt.A.X, minAt.A.Y)
		fd := newFinding("dfm.track", "dfm.track", "dfm", SevError, Args{"w": fm(minTrack, 3), "layer": minAt.Layer, "net": minAt.Net, "fab": fab.Name, "min": fm(fab.MinTrack, 3)})
		fd.X, fd.Y, fd.Layer, fd.Value, fd.Limit = x, y, minAt.Layer, minTrack, fab.MinTrack
		fs = append(fs, fd)
	}
	// via drill / annular ring / aspect
	// Per-via rules are grouped by via geometry: one finding per offending via size,
	// so a board with 100 identical vias gets one actionable item, not 100.
	type viaGroup struct {
		v     kicad.Via
		count int
		nets  map[string]bool
	}
	groups := map[string]*viaGroup{}
	var order []string
	for _, v := range b.Vias {
		k := fmt.Sprintf("%.3f/%.3f", v.Size, v.Drill)
		g := groups[k]
		if g == nil {
			g = &viaGroup{v: v, nets: map[string]bool{}}
			groups[k] = g
			order = append(order, k)
		}
		g.count++
		g.nets[v.Net] = true
	}
	for _, k := range order {
		g := groups[k]
		v := g.v
		ring := (v.Size - v.Drill) / 2
		x, y := at(v.At.X, v.At.Y)
		nets := make([]string, 0, len(g.nets))
		for n := range g.nets {
			nets = append(nets, n)
		}
		sort.Strings(nets)
		if len(nets) > 4 {
			nets = append(nets[:4], "…")
		}
		base := Args{"net": strings.Join(nets, ", "), "count": fi(g.count), "size": fm(v.Size, 2), "drill": fm(v.Drill, 2)}
		with := func(extra Args) Args {
			a := Args{}
			for k, v := range base {
				a[k] = v
			}
			for k, v := range extra {
				a[k] = v
			}
			return a
		}
		if v.Drill+1e-6 < fab.MinDrill {
			fd := newFinding("dfm.viadrill."+k, "dfm.viadrill", "dfm", SevError, with(Args{"d": fm(v.Drill, 3), "min": fm(fab.MinDrill, 3)}))
			fd.X, fd.Y, fd.Value, fd.Limit = x, y, v.Drill, fab.MinDrill
			fs = append(fs, fd)
		}
		if ring+1e-6 < fab.MinAnnular {
			fd := newFinding("dfm.annular."+k, "dfm.annular", "dfm", SevWarning, with(Args{"ring": fm(ring, 3), "min": fm(fab.MinAnnular, 3)}))
			fd.X, fd.Y, fd.Value, fd.Limit = x, y, ring, fab.MinAnnular
			fs = append(fs, fd)
		}
		if v.Drill > 0 && b.Thickness/v.Drill > fab.MaxAspect {
			fd := newFinding("dfm.aspect."+k, "dfm.aspect", "dfm", SevWarning, with(Args{"ratio": fm(b.Thickness/v.Drill, 1), "max": fm(fab.MaxAspect, 0)}))
			fd.X, fd.Y = x, y
			fs = append(fs, fd)
		}
	}
	// copper/holes to board edge
	poly := chainOutline(b.Outline)
	edgeDist := func(x, y float64) float64 {
		d := math.Inf(1)
		for _, s := range b.Outline {
			d = math.Min(d, s.DistPt(pt(x, y)))
		}
		return d
	}
	if len(poly) >= 3 {
		worst := map[string]bool{}
		for _, t := range b.Tracks {
			for _, e := range []struct{ x, y float64 }{{t.A.X, t.A.Y}, {t.B.X, t.B.Y}} {
				d := edgeDist(e.x, e.y) - t.Width/2
				if d < fab.MinCopperEdge && !worst[t.Net] {
					worst[t.Net] = true
					x, y := at(e.x, e.y)
					fd := newFinding("dfm.edge."+t.Net, "dfm.edge", "dfm", SevWarning, Args{"net": t.Net, "d": fm(d, 2), "min": fm(fab.MinCopperEdge, 2)})
					fd.X, fd.Y, fd.Layer, fd.Value, fd.Limit = x, y, t.Layer, d, fab.MinCopperEdge
					fs = append(fs, fd)
				}
			}
		}
		for _, p := range b.Pads() {
			if p.Drill <= 0 {
				continue
			}
			d := edgeDist(p.At.X, p.At.Y) - p.Drill/2
			if d < fab.MinHoleToEdge && !strings.HasPrefix(p.Ref, "H") && !strings.HasPrefix(p.Ref, "MH") {
				x, y := at(p.At.X, p.At.Y)
				fd := newFinding("dfm.holeedge."+p.ID(), "dfm.holeedge", "dfm", SevWarning, Args{"pad": p.ID(), "d": fm(d, 2), "min": fm(fab.MinHoleToEdge, 2)})
				fd.X, fd.Y, fd.Refs = x, y, []string{p.Ref}
				fs = append(fs, fd)
			}
		}
	}
	// Courtyard overlaps (placement collisions)
	fps := b.Footprints
	under := map[string][]string{} // socketed module → parts below it
	for i := 0; i < len(fps); i++ {
		for j := i + 1; j < len(fps); j++ {
			a, c := fps[i], fps[j]
			if a.Layer != c.Layer || a.Ref == "" || c.Ref == "" || a.DNP || c.DNP || !takesSpace(a) || !takesSpace(c) {
				continue
			}
			if a.Courtyard.Overlaps(c.Courtyard) {
				area, center := geom.OverlapArea(courtyardOutline(a), courtyardOutline(c))
				if area < 0.05 {
					continue
				}
				if underModule(a, c) {
					under[a.Ref] = append(under[a.Ref], c.Ref)
					continue
				} else if underModule(c, a) {
					under[c.Ref] = append(under[c.Ref], a.Ref)
					continue
				}
				x, y := at(center.X, center.Y)
				fd := newFinding("dfm.courtyard."+a.Ref+"."+c.Ref, "dfm.courtyard", "dfm", SevWarning, Args{"a": a.Ref, "b": c.Ref, "area": fm(area, 2)})
				fd.X, fd.Y, fd.Refs = x, y, []string{a.Ref, c.Ref}
				fs = append(fs, fd)
			}
		}
	}
	for _, f := range fps {
		if parts := under[f.Ref]; len(parts) > 0 {
			c := f.Courtyard.Center()
			fd := newFinding("dfm.undermodule."+f.Ref, "dfm.undermodule", "dfm", SevInfo, Args{"ref": f.Ref, "list": list(parts)})
			fd.X, fd.Y = at(c.X, c.Y)
			fd.Refs = append([]string{f.Ref}, parts...)
			fs = append(fs, fd)
			delete(under, f.Ref)
		}
	}
	// Unrouted pads: a net pad not touched by any track, via, zone or other pad on the same net
	fs = append(fs, checkConnectivity(b)...)
	return fs
}

// takesSpace is false for logos, fiducial text and other drawings without pads or a courtyard.
func takesSpace(f *kicad.Footprint) bool { return len(f.Pads) > 0 || len(f.CourtyardOutline) > 0 }

// courtyardOutline is the courtyard as drawn, or the bounding box when it is missing or not closed.
func courtyardOutline(f *kicad.Footprint) []geom.Seg {
	if geom.Closed(f.CourtyardOutline, 0.01) {
		return f.CourtyardOutline
	}
	return f.Courtyard.Segs()
}

// checkConnectivity finds pads that are electrically isolated from the rest of their net.
func checkConnectivity(b *kicad.Board) []Finding {
	var fs []Finding
	padsByNet := map[string][]*kicad.Pad{}
	for _, p := range b.Pads() {
		if p.Net != "" && p.Kind != "np_thru_hole" && !strings.HasPrefix(p.Net, "unconnected-") {
			padsByNet[p.Net] = append(padsByNet[p.Net], p)
		}
	}
	for net, pads := range padsByNet {
		if len(pads) < 2 {
			continue
		}
		nb := buildNet(b, net, DCOptions{TempC: 25, PlatingUm: 20, MaxCells: 4000})
		// union-find over network elements
		parent := make([]int, nb.sys.N)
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
		for _, e := range nb.elements {
			parent[find(e.n1)] = find(e.n2)
		}
		groups := map[int][]string{}
		for _, p := range pads {
			ln := nb.padNode[p]
			for _, l := range b.CopperLayers {
				if n, ok := ln[l]; ok {
					groups[find(n)] = append(groups[find(n)], p.ID())
					break
				}
			}
		}
		if len(groups) > 1 {
			var parts []string
			var refs []string
			for _, g := range groups {
				sort.Strings(g)
				parts = append(parts, "{"+strings.Join(g, " ")+"}")
				for _, id := range g {
					refs = append(refs, strings.SplitN(id, ".", 2)[0])
				}
			}
			sort.Strings(parts)
			fd := newFinding("conn."+net, "conn.split", "dfm", SevError, Args{"n": fi(len(groups)), "net": net, "groups": strings.Join(parts, " ")})
			fd.Refs = dedupeStr(refs)
			fs = append(fs, fd)
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].ID < fs[j].ID })
	return fs
}

func dedupeStr(ss []string) []string {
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
