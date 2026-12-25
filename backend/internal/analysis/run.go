package analysis

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"time"

	"boardcheck/internal/bom"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/geom"
	"boardcheck/internal/gerber"
	"boardcheck/internal/kicad"
)

// Input is everything one validation run needs.
type Input struct {
	PCB      []byte // optional: without it only the fab package and BOM are checked
	Source   *ImportInfo
	BOM      []byte // optional
	Gerbers  []gerber.File
	Firmware *fwsim.Result // optional: what the uploaded firmware did in the simulator
	Scenario Scenario
	MaxCells int // thermal grid budget, default 12000
}

// BoardInfo summarises the parsed PCB (also used to draw it in the UI).
type BoardInfo struct {
	Version      string     `json:"version"`
	WidthMM      float64    `json:"widthMm"`
	HeightMM     float64    `json:"heightMm"`
	ThicknessMM  float64    `json:"thicknessMm"`
	CopperLayers []string   `json:"copperLayers"`
	Footprints   int        `json:"footprints"`
	Pads         int        `json:"pads"`
	Tracks       int        `json:"tracks"`
	Vias         int        `json:"vias"`
	Zones        int        `json:"zones"`
	Nets         []string   `json:"nets"`
	BBox         geom.Rect  `json:"bbox"`
	Outline      []geom.Seg `json:"outline"`
	Parts        []PartGeo  `json:"parts"`
	Modules      []Module   `json:"modules,omitempty"`
	TrackGeo     []TrackGeo `json:"tracks2d"`
	Warnings     []string   `json:"warnings,omitempty"`
}

type PartGeo struct {
	Ref   string    `json:"ref"`
	Value string    `json:"value"`
	Lib   string    `json:"lib"`
	Layer string    `json:"layer"`
	Box   geom.Rect `json:"box"`
	X     float64   `json:"x"`
	Y     float64   `json:"y"`
}

type TrackGeo struct {
	A     geom.Pt `json:"a"`
	B     geom.Pt `json:"b"`
	W     float64 `json:"w"`
	Layer string  `json:"l"`
	Net   string  `json:"n"`
}

// PowerResult bundles the DC simulation.
type PowerResult struct {
	Nets     []NetResult  `json:"nets"`
	Loads    []LoadResult `json:"loads"`
	Hotspots []Element    `json:"hotspots"` // worst conductors across all nets
}

// Score is the go/no-go summary.
type Score struct {
	Verdict  string `json:"verdict"` // pass | review | fail
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
	Infos    int    `json:"infos"`
	Score    int    `json:"score"` // 0..100
}

// Report is the full output of a run.
// ImportInfo describes a board converted from another EDA tool.
type ImportInfo struct {
	Format   string   `json:"format"` // altium, easyeda-std, easyeda-pro, eagle
	Label    string   `json:"label"`
	Messages []string `json:"messages,omitempty"`
}

type Report struct {
	GeneratedAt time.Time       `json:"generatedAt"`
	Mode        string          `json:"mode"` // full | fab-only
	Source      *ImportInfo     `json:"source,omitempty"`
	DurationMS  int64           `json:"durationMs"`
	Board       BoardInfo       `json:"board"`
	Scenario    Scenario        `json:"scenario"`
	Fab         FabProfile      `json:"fabProfile"`
	Score       Score           `json:"score"`
	Findings    []Finding       `json:"findings"`
	BOM         *BOMSummary     `json:"bom,omitempty"`
	Gerber      *FabSummary     `json:"gerber,omitempty"`
	Power       *PowerResult    `json:"power,omitempty"`
	Thermal     *ThermalResult  `json:"thermal,omitempty"`
	Firmware    *FirmwareResult `json:"firmware,omitempty"`
	GPIO        *GPIOMap        `json:"gpio,omitempty"`
	Params      []Param         `json:"params"`
	Notes       []string        `json:"notes"`
	NoteMsgs    []Msg           `json:"noteMsgs"`
}

func (r *Report) addNote(code string, a Args) {
	r.Notes = append(r.Notes, msgText(code, a))
	r.NoteMsgs = append(r.NoteMsgs, Msg{Code: code, Args: a})
}

// Run performs the full validation.
func Run(in Input) (*Report, error) {
	if len(in.PCB) == 0 {
		return runFabOnly(in)
	}
	t0 := time.Now()
	board, err := kicad.ParseBoard(string(in.PCB))
	if err != nil {
		return nil, fmt.Errorf("pcb: %w", err)
	}
	if board.BBox.Empty() {
		return nil, errors.New("pcb: the board is empty (no outline, tracks or footprints)")
	}
	board.ResolvePadLayers()
	if in.MaxCells == 0 {
		in.MaxCells = 12000
	}
	sc := AutoComplete(in.Scenario, board)
	fab, ok := FabProfiles[sc.FabProfile]
	if !ok {
		fab = FabProfiles["jlcpcb-standard"]
	}
	rep := &Report{GeneratedAt: time.Now().UTC(), Mode: "full", Source: in.Source, Board: boardInfo(board), Scenario: sc, Fab: fab}
	rep.Findings = append(rep.Findings, importFindings(in.Source)...)
	rep.Board.Modules = sc.Modules
	rep.addNote("note.dc", nil)
	rep.addNote("note.thermal", nil)
	if len(board.Footprints) == 0 {
		rep.Findings = append(rep.Findings, newFinding("pcb.empty", "pcb.empty", "dfm", SevError, nil))
	}

	// BOM
	if len(in.BOM) > 0 {
		bm, err := bom.Parse(in.BOM)
		if err != nil {
			rep.Findings = append(rep.Findings, newFinding("bom.parse", "bom.parse", "bom", SevError, Args{"err": err.Error()}))
		} else {
			fs, sum := checkBOM(board, bm)
			rep.Findings = append(rep.Findings, fs...)
			rep.BOM = sum
			// apply DNP from BOM to the board so loads/heat skip them
			for _, l := range bm.Lines {
				if f := board.FootprintByRef(l.Ref); f != nil && l.DNP {
					f.DNP = true
				}
			}
		}
	} else {
		rep.addNote("note.nobom", nil)
	}

	// Gerber
	if len(in.Gerbers) > 0 {
		pkg, err := gerber.ParsePackage(in.Gerbers)
		if err != nil {
			rep.Findings = append(rep.Findings, newFinding("fab.parse", "fab.parse", "fab", SevError, Args{"err": err.Error()}))
		} else {
			fs, sum := checkGerber(board, pkg, fab)
			rep.Findings = append(rep.Findings, fs...)
			rep.Gerber = sum
		}
	} else {
		rep.addNote("note.nogerber", nil)
	}

	rep.Findings = append(rep.Findings, checkDFM(board, fab)...)

	// Power and temperature depend on each other: hot copper has more resistance, which makes
	// more heat. Solve both in turn until the hotspot settles.
	// Voltage drop and current limits use the full load current; heat uses what the firmware's
	// PWM lets through.
	heat := firmwareHeat(board, sc, in.Firmware)
	pwm := heat.scaled(sc)
	heat = heat.averaged()
	solve := func(prev *ThermalResult) (*PowerResult, []Finding, *ThermalResult) {
		power, pfs := runPower(board, sc, prev)
		hot := power
		if pwm {
			hot, _ = runPower(board, heat.rms, prev)
		}
		var copper []Element
		for _, n := range hot.Nets {
			copper = append(copper, n.all...)
		}
		return power, pfs, SolveThermal(board, heatSources(board, sc, heat, power), copper, sc.AmbientC, sc.AirflowMS, sc.PlatingUm, in.MaxCells)
	}
	power, pfs, th := solve(nil)
	for i := 0; i < 5 && th.Converged && th.MaxC-sc.AmbientC > 2; i++ {
		last := th.MaxC
		power, pfs, th = solve(th)
		if math.Abs(th.MaxC-last) < 0.2 {
			break
		}
	}
	if th.MaxC-sc.AmbientC > 2 {
		rep.addNote("note.coupled", Args{"t": fm(th.MaxC, 0)})
	}
	rep.Power = power
	if len(power.Nets) == 0 {
		rep.Findings = append(rep.Findings, newFinding("power.none", "power.none", "power", SevWarning, nil))
	}
	rep.Findings = append(rep.Findings, pfs...)
	rep.Findings = append(rep.Findings, coverageFindings(board, sc)...)
	rep.Findings = append(rep.Findings, droppedLoads(board, in.Scenario, sc)...)
	rep.Thermal = th
	rep.Params = paramsUsed(board, sc, th)
	rep.Findings = append(rep.Findings, thermalFindings(th, sc)...)
	if !th.Converged {
		rep.Findings = append(rep.Findings, newFinding("thermal.solver", "thermal.solver", "thermal", SevWarning, nil))
	}

	if in.Firmware != nil {
		checkFirmware(rep, board, in.Firmware)
		if pwm {
			rep.addNote("note.fw.duty", Args{"list": heat.describe()})
		} else if in.Firmware.Simulated {
			rep.addNote("note.fw.full", nil)
		}
	}
	rep.GPIO = gpioMap(board, sc.Modules)

	sortFindings(rep.Findings)
	rep.Score = score(rep.Findings)
	rep.normalize()
	rep.DurationMS = time.Since(t0).Milliseconds()
	return rep, nil
}

// runFabOnly checks a fabrication package (Gerber/drill) and BOM without the PCB source,
// e.g. boards from tools Probatio cannot import. No power/thermal simulation is possible.
func runFabOnly(in Input) (*Report, error) {
	t0 := time.Now()
	if len(in.Gerbers) == 0 && len(in.BOM) == 0 {
		return nil, fmt.Errorf("nothing to check: upload a PCB, or Gerbers and/or a BOM")
	}
	sc := in.Scenario
	if sc.FabProfile == "" {
		sc.FabProfile = "jlcpcb-standard"
	}
	fab, ok := FabProfiles[sc.FabProfile]
	if !ok {
		fab = FabProfiles["jlcpcb-standard"]
	}
	rep := &Report{GeneratedAt: time.Now().UTC(), Mode: "fab-only", Scenario: sc, Fab: fab}
	rep.addNote("note.fabonly", nil)
	var pkg *gerber.Package
	if len(in.Gerbers) > 0 {
		p, err := gerber.ParsePackage(in.Gerbers)
		if err != nil {
			rep.Findings = append(rep.Findings, newFinding("fab.parse", "fab.parse", "fab", SevError, Args{"err": err.Error()}))
		} else {
			pkg = p
			fs, sum := checkGerber(nil, pkg, fab)
			rep.Findings = append(rep.Findings, fs...)
			rep.Gerber = sum
			rep.Board = gerberBoardInfo(pkg, sum)
		}
	} else {
		rep.addNote("note.nogerber", nil)
	}
	if len(in.BOM) > 0 {
		bm, err := bom.Parse(in.BOM)
		if err != nil {
			rep.Findings = append(rep.Findings, newFinding("bom.parse", "bom.parse", "bom", SevError, Args{"err": err.Error()}))
		} else {
			fs, sum := checkBOMStandalone(bm)
			rep.Findings = append(rep.Findings, fs...)
			rep.BOM = sum
		}
	} else {
		rep.addNote("note.nobom", nil)
	}
	sortFindings(rep.Findings)
	rep.Score = score(rep.Findings)
	rep.normalize()
	rep.DurationMS = time.Since(t0).Milliseconds()
	return rep, nil
}

// gerberBoardInfo derives what can be known about the board from its Gerbers.
func gerberBoardInfo(pkg *gerber.Package, sum *FabSummary) BoardInfo {
	bi := BoardInfo{WidthMM: sum.OutlineW, HeightMM: sum.OutlineH, ThicknessMM: 1.6}
	if pkg.Job != nil && pkg.Job.BoardThickness > 0 {
		bi.ThicknessMM = pkg.Job.BoardThickness
	}
	for _, l := range pkg.ByKind(gerber.KindCopper, "") {
		name := map[string]string{gerber.SideTop: "F.Cu", gerber.SideBottom: "B.Cu"}[l.Side]
		if name == "" {
			name = fmt.Sprintf("In%d.Cu", max(1, l.CopperIdx-1))
		}
		bi.CopperLayers = append(bi.CopperLayers, name)
	}
	sort.SliceStable(bi.CopperLayers, func(i, j int) bool { return copperRank(bi.CopperLayers[i]) < copperRank(bi.CopperLayers[j]) })
	if prof := pkg.ByKind(gerber.KindProfile, ""); len(prof) > 0 && prof[0].BBox != nil {
		b := prof[0].BBox
		bi.BBox = geom.Rect{Min: geom.Pt{X: b.MinX, Y: -b.MaxY}, Max: geom.Pt{X: b.MaxX, Y: -b.MinY}}
	}
	return bi
}

func copperRank(n string) int {
	switch n {
	case "F.Cu":
		return 0
	case "B.Cu":
		return 1000
	}
	return 1
}

func importFindings(src *ImportInfo) []Finding {
	if src == nil || src.Format == "" || src.Format == "kicad" {
		return nil
	}
	fd := newFinding("import.converted", "import.converted", "fab", SevInfo, Args{"tool": src.Label, "n": fi(len(src.Messages))})
	if len(src.Messages) > 0 {
		shown := src.Messages
		if len(shown) > 12 {
			shown = append(append([]string{}, shown[:12]...), fmt.Sprintf("… +%d", len(src.Messages)-12))
		}
		fd2 := newFinding("import.warnings", "import.warnings", "fab", SevWarning, Args{"tool": src.Label, "n": fi(len(src.Messages)), "list": strings.Join(shown, " · ")})
		return []Finding{fd, fd2}
	}
	return []Finding{fd}
}

// runPower solves every supply and return net. th gives the copper temperature; nil means ambient.
func runPower(b *kicad.Board, sc Scenario, th *ThermalResult) (*PowerResult, []Finding) {
	var fs []Finding
	pr := &PowerResult{}
	opt := DCOptions{TempC: sc.AmbientC, PlatingUm: sc.PlatingUm, MaxCells: 6000}
	if th != nil {
		opt.TempAt = th.tempAt()
	}
	railByNet := map[string]Rail{}
	onBoard := map[string]bool{}
	for _, n := range b.Nets {
		onBoard[n] = true
	}
	for _, r := range sc.Rails {
		railByNet[r.Net] = r
		switch {
		case !onBoard[r.Net] || strings.HasPrefix(r.Net, "unconnected-"):
			fs = append(fs, newFinding("power.rail.badnet."+r.Net, "power.rail.badnet", "power", SevWarning, Args{"net": r.Net}))
		case len(r.Source) == 0 && !IsGround(r.Net):
			fs = append(fs, newFinding("power.rail.nosource."+r.Net, "power.rail.nosource", "power", SevWarning, Args{"net": r.Net}))
		}
	}
	// Collect sinks per net: loads draw from supply net and return to ground net.
	sinks := map[string]map[*kicad.Pad]float64{}
	addSink := func(net string, pads []*kicad.Pad, amps float64) {
		if len(pads) == 0 {
			return
		}
		if sinks[net] == nil {
			sinks[net] = map[*kicad.Pad]float64{}
		}
		for _, p := range pads {
			sinks[net][p] += amps / float64(len(pads))
		}
	}
	type loadPads struct {
		l        Load
		sup, ret []*kicad.Pad
	}
	var lps []loadPads
	for _, l := range sc.Loads {
		f := b.FootprintByRef(l.Ref)
		if f == nil {
			fs = append(fs, newFinding("power.load."+l.Ref, "power.load.unknown", "power", SevWarning, Args{"ref": l.Ref}))
			continue
		}
		sup, ret := padsOf(b, l.Ref, l.Net), padsOf(b, l.Ref, l.ReturnNet)
		if l.Net == "" {
			if len(ret) == 0 {
				fs = append(fs, newFinding("power.load.nopin."+l.Ref, "power.load.nopin", "power", SevWarning, Args{"ref": l.Ref, "net": l.ReturnNet}))
				continue
			}
			addSink(l.ReturnNet, ret, -l.CurrentA)
			continue
		}
		if len(sup) == 0 {
			fs = append(fs, newFinding("power.load.nopin."+l.Ref, "power.load.nopin", "power", SevWarning, Args{"ref": l.Ref, "net": l.Net}))
			continue
		}
		addSink(l.Net, sup, l.CurrentA)
		// Return current enters the ground net at the load: a negative sink.
		addSink(l.ReturnNet, ret, -l.CurrentA)
		lps = append(lps, loadPads{l, sup, ret})
	}
	// Regulators: input draw on InNet, including what converters further down need
	tree := newSupplyTree(sc)
	for _, rg := range tree.conv {
		iin, iout := tree.input(rg), tree.output(rg)
		addSink(rg.InNet, padsOf(b, rg.Ref, rg.InNet), iin)
		if rg.Type == "switch" {
			continue // pass element: input current equals output current, nothing returns locally
		}
		// The loads' return current (iout) flows into the regulator's ground pin and iin leaves
		// it toward the source, so the net injection at the regulator is iin − iout.
		addSink(rg.ReturnNet, padsOf(b, rg.Ref, rg.ReturnNet), -(iin - iout))
	}
	// Ground net: its "source" is the supply connector's ground pins, which take back all current.
	gndSources := map[string][]*kicad.Pad{}
	for _, r := range sc.Rails {
		if IsGround(r.Net) {
			continue
		}
		for _, s := range r.Source {
			for _, ret := range sc.Loads {
				if ret.Net == r.Net {
					gndSources[ret.ReturnNet] = append(gndSources[ret.ReturnNet], padsOf(b, strings.SplitN(s, ".", 2)[0], ret.ReturnNet)...)
					break
				}
			}
		}
	}
	nets := map[string]bool{}
	for n := range sinks {
		nets[n] = true
	}
	var names []string
	for n := range nets {
		names = append(names, n)
	}
	sort.Strings(names)
	results := map[string]*NetResult{}
	for _, n := range tree.solveOrder(names) {
		var src []*kicad.Pad
		v := 0.0
		if r, ok := railByNet[n]; ok && !IsGround(n) {
			v = r.Voltage
			for _, s := range r.Source {
				src = append(src, outputPads(b, sc.Regulators, s, n)...)
			}
			// Behind a fuse, FET or diode the rail starts at what is left of the input voltage.
			for _, rg := range sc.Regulators {
				up := results[rg.InNet]
				if rg.Type != "switch" || rg.OutNet != n || up == nil {
					continue
				}
				for _, p := range padsOf(b, rg.Ref, rg.InNet) {
					if x, ok := up.padV[p.ID()]; ok && !math.IsNaN(x) {
						v = math.Min(v, x-passDrop(rg, tree.output(rg)))
					}
				}
			}
		} else {
			// Return current flows back to where the ground rail enters (battery/DC jack) when known.
			if r, ok := railByNet[n]; ok {
				for _, s := range r.Source {
					src = append(src, padsOf(b, s, n)...)
				}
			}
			if len(src) == 0 {
				src = uniqPads(gndSources[n])
			}
		}
		if len(src) == 0 {
			fs = append(fs, newFinding("power.nosource."+n, "power.nosource", "power", SevWarning, Args{"net": n}))
			continue
		}
		// a source pad cannot also be a sink
		for _, p := range src {
			delete(sinks[n], p)
		}
		res, err := solveNet(b, n, v, src, sinks[n], opt)
		if err != nil {
			fs = append(fs, newFinding("power.solve."+n, "power.solve", "power", SevWarning, Args{"net": n, "err": err.Error()}))
			continue
		}
		res.IsReturn = IsGround(n)
		if res.IsReturn {
			res.TotalA = math.Abs(res.TotalA)
		}
		results[n] = res
		pr.Nets = append(pr.Nets, *res)
		if len(res.Unreached) > 0 {
			fs = append(fs, newFinding("power.unreached."+n, "power.unreached", "power", SevError, Args{"net": n, "pins": list(res.Unreached)}))
		}
		if !res.Converged {
			fs = append(fs, newFinding("power.solver."+n, "power.solver", "power", SevWarning, Args{"net": n}))
		}
	}
	// Per-load results
	for _, lp := range lps {
		lr := LoadResult{Ref: lp.l.Ref, Net: lp.l.Net, ReturnNet: lp.l.ReturnNet, CurrentA: lp.l.CurrentA, Assumed: lp.l.Assumed, Connected: true}
		vNom := railByNet[lp.l.Net].Voltage
		if sr := results[lp.l.Net]; sr != nil {
			lr.SupplyV = math.Inf(1)
			for _, p := range lp.sup {
				if v, ok := sr.padV[p.ID()]; ok {
					if math.IsNaN(v) {
						lr.Connected = false
						continue
					}
					lr.SupplyV = math.Min(lr.SupplyV, v)
				}
			}
			if math.IsInf(lr.SupplyV, 1) {
				lr.SupplyV = 0
				lr.Connected = false
			}
		}
		if rr := results[lp.l.ReturnNet]; rr != nil {
			for _, p := range lp.ret {
				if v, ok := rr.padV[p.ID()]; ok && !math.IsNaN(v) {
					lr.ReturnV = math.Max(lr.ReturnV, v)
				}
			}
		}
		lr.EffectiveV = lr.SupplyV - lr.ReturnV
		if vNom > 0 {
			lr.DropPct = (vNom - lr.EffectiveV) / vNom * 100
		}
		lr.SupplyV, lr.ReturnV, lr.EffectiveV, lr.DropPct = round(lr.SupplyV, 4), round(lr.ReturnV, 4), round(lr.EffectiveV, 4), round(lr.DropPct, 3)
		pr.Loads = append(pr.Loads, lr)
		limit := railByNet[lp.l.Net].MaxDropPct
		if lr.Connected && limit > 0 && lr.DropPct > limit {
			f := b.FootprintByRef(lp.l.Ref)
			x, y := at(f.At.X, f.At.Y)
			sev := SevWarning
			if lr.DropPct > 2*limit {
				sev = SevError
			}
			fd := newFinding("power.drop."+lp.l.Ref, "power.drop", "power", sev, Args{"ref": lp.l.Ref, "drop": fm(lr.DropPct, 1), "veff": fm(lr.EffectiveV, 3), "vsup": fm(lr.SupplyV, 3), "vret": fm(lr.ReturnV, 3), "vnom": fm(vNom, 2), "ma": fm(lp.l.CurrentA*1000, 0), "limit": fm(limit, 1)})
			fd.Refs, fd.X, fd.Y, fd.Value, fd.Limit = []string{lp.l.Ref}, x, y, lr.DropPct, limit
			fs = append(fs, fd)
		}
	}
	// Hotspots and current-capacity bottlenecks
	var all []Element
	for _, n := range pr.Nets {
		all = append(all, n.Elements...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].RiseC > all[j].RiseC })
	if len(all) > 30 {
		all = all[:30]
	}
	pr.Hotspots = all
	flagged := map[string]bool{}
	for _, e := range all {
		key := e.Net + e.Kind + e.Ref
		if flagged[key] {
			continue
		}
		if e.RiseC < 10 && e.CurrentA < e.LimitA*0.8 {
			continue
		}
		flagged[key] = true
		segLen := e.A.Dist(e.B)
		sev := SevWarning
		if (e.RiseC > 20 && (segLen >= 1 || e.Kind != ElTrack)) || e.JAmm2 > 100 {
			sev = SevError
		}
		x, y := at((e.A.X+e.B.X)/2, (e.A.Y+e.B.Y)/2)
		neck := ""
		if e.Kind == ElTrack && segLen < 1 {
			neck = fm(segLen, 2)
		}
		fd := newFinding("current."+e.Net+"."+e.Kind+fmt.Sprintf(".%.1f.%.1f", e.A.X, e.A.Y), "current."+e.Kind, "current", sev,
			Args{"net": e.Net, "layer": e.Layer, "amps": fm(e.CurrentA, 2), "rise": fm(e.RiseC, 0), "rise1": fm(e.RiseC, 1), "w": fm(e.Width, 3), "j": fm(e.JAmm2, 1), "limit": fm(e.LimitA, 2), "neck": neck})
		fd.X, fd.Y, fd.Layer, fd.Value, fd.Limit = x, y, e.Layer, e.CurrentA, e.LimitA
		fs = append(fs, fd)
	}
	// Source capability
	for _, r := range sc.Rails {
		if r.MaxCurrentA <= 0 {
			continue
		}
		if res := results[r.Net]; res != nil && res.TotalA > r.MaxCurrentA {
			fd := newFinding("power.budget."+r.Net, "power.budget", "power", SevError, Args{"net": r.Net, "amps": fm(res.TotalA, 2), "max": fm(r.MaxCurrentA, 2)})
			fd.Value, fd.Limit = res.TotalA, r.MaxCurrentA
			fs = append(fs, fd)
		}
	}
	return pr, fs
}

// isOffBoard reports parts whose "load" is really something wired to them
// (motor, battery, LED strip): its power is not dissipated on this PCB.
func isOffBoard(f *kicad.Footprint) bool {
	switch bom.Prefix(f.Ref) {
	case "J", "P", "CN", "X", "TB", "BT", "M", "MOT":
		return true
	}
	return false
}

func uniqPads(ps []*kicad.Pad) []*kicad.Pad {
	seen := map[*kicad.Pad]bool{}
	var out []*kicad.Pad
	for _, p := range ps {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// heatSources derives per-part dissipation. full is the scenario with every load on; h has the
// currents that make heat.
func heatSources(b *kicad.Board, full Scenario, h heatLoads, pr *PowerResult) []HeatSource {
	sc := h.avg
	override := map[string]PartThermal{}
	for _, p := range sc.Parts {
		override[p.Ref] = p
	}
	loadA := map[string]Load{}
	for _, l := range sc.Loads {
		loadA[l.Ref] = l
	}
	railV := map[string]float64{}
	for _, r := range sc.Rails {
		railV[r.Net] = r.Voltage
	}
	effV := map[string]float64{}
	for _, l := range pr.Loads {
		effV[l.Ref] = l.EffectiveV
	}
	tree, rmsTree := newSupplyTree(sc), newSupplyTree(h.rms)
	catch, catchShare := catchLosses(b, sc)
	var out []HeatSource
	for _, f := range b.Footprints {
		if f.DNP {
			continue
		}
		theta, maxT := partThermal(f)
		s := HeatSource{Ref: f.Ref, Layer: f.Layer, ThetaJB: theta, MaxTempC: maxT, rect: f.Courtyard, Socketed: isSocketed(f)}
		if s.Socketed {
			for _, p := range f.Pads {
				s.pins = append(s.pins, p.At)
			}
		}
		if s.Layer == "" {
			s.Layer = "F.Cu"
		}
		if o, ok := override[f.Ref]; ok {
			if o.ThetaJB > 0 {
				s.ThetaJB = o.ThetaJB
			}
			if o.MaxTempC > 0 {
				s.MaxTempC = o.MaxTempC
			}
			if o.PowerW != nil {
				s.PowerW = *o.PowerW
				s.setBasis("basis.user", nil)
				out = append(out, s)
				continue
			}
		}
		// regulators
		handled := false
		for _, rg := range sc.Regulators {
			if rg.Ref != f.Ref || isOffBoard(f) {
				continue
			}
			iout := tree.output(rg)
			vin, vout := railV[rg.InNet], railV[rg.OutNet]
			if rg.Type == "switch" {
				irms := rmsTree.output(rg)
				s.PowerW = iout*rg.DropV + irms*irms*passRon(rg)
				if rg.DropV > 0 {
					s.setBasis("basis.diode", Args{"a": fm(iout, 2), "v": fm(rg.DropV, 2)})
				} else {
					s.setBasis("basis.switch", Args{"a": fm(irms, 2), "ron": fm(passRon(rg)*1000, 0)})
				}
			} else if rg.Type == "switching" {
				eff := efficiency(rg)
				s.PowerW = math.Max(0, vout*iout*(1/eff-1)-catchShare[f.Ref])
				s.setBasis("basis.switching", Args{"eff": fm(eff*100, 0)})
			} else {
				s.PowerW = (vin-vout)*iout + vin*rg.QuiescentA
				s.setBasis("basis.linear", Args{"vin": fm(vin, 2), "vout": fm(vout, 2), "ma": fm(iout*1000, 0)})
				if l, ok := loadA[f.Ref]; ok { // a dev board: its own current and what its LDO gives to the 3V3 rail
					s.PowerW += vin * l.CurrentA
					s.Assumed = l.Assumed
					s.setBasis("basis.board", Args{"vin": fm(vin, 1), "vout": fm(vout, 1), "ma": milli(l.CurrentA), "ext": milli(iout)})
				}
			}
			handled = true
		}
		if c, ok := catch[f.Ref]; ok && !handled {
			s.PowerW = c.powerW
			s.setBasis("basis.catch", Args{"a": fm(c.amps, 2), "v": fm(c.vf, 2), "off": fm(c.offPct, 0)})
			handled = true
		}
		if !handled && bom.Prefix(f.Ref) == "Q" && hasGround(f) {
			// low-side switch: conduction loss while on
			if a := switchedCurrent(b, full, f); a > 0 {
				d, ok := h.duty[f.Ref]
				if !ok {
					d = 1
				}
				ron := lowSideRon(f)
				s.PowerW = a * a * ron * d
				s.setBasis("basis.fet", Args{"a": fm(a, 2), "ron": fm(ron*1000, 0), "duty": fm(d*100, 0)})
				s.Assumed = true
				handled = true
			}
		}
		if !handled {
			if l, ok := loadA[f.Ref]; ok && isOffBoard(f) {
				s.setBasis("basis.offboard", nil)
			} else if ok {
				v := effV[f.Ref]
				if v == 0 {
					v = railV[l.Net]
				}
				s.PowerW = v * l.CurrentA
				s.setBasis("basis.load", Args{"v": fm(v, 2), "ma": milli(l.CurrentA)})
				s.Assumed = l.Assumed
				// LEDs: most of the power is in the LED+resistor; approximate LED Vf
				if bom.Prefix(f.Ref) == "D" {
					s.PowerW = 2.0 * l.CurrentA
					s.setBasis("basis.led", Args{"ma": fm(l.CurrentA*1000, 0)})
				}
			}
		}
		if s.PowerW > 0 || s.MaxTempC > 0 {
			out = append(out, s)
		}
	}
	// Series resistors feeding LEDs: estimate (Vrail - Vf) * I when the LED is a load
	for i := range out {
		f := b.FootprintByRef(out[i].Ref)
		if bom.Prefix(f.Ref) != "R" || out[i].PowerW > 0 {
			continue
		}
		rv := bom.ParseValue("R", f.Value)
		if rv.Base <= 0 {
			continue
		}
		for _, p := range f.Pads {
			for _, l := range sc.Loads {
				lf := b.FootprintByRef(l.Ref)
				if lf == nil || bom.Prefix(lf.Ref) != "D" {
					continue
				}
				for _, lp := range lf.Pads {
					if lp.Net == p.Net && lp.Net != l.Net && lp.Net != l.ReturnNet {
						out[i].PowerW = l.CurrentA * l.CurrentA * rv.Base
						out[i].setBasis("basis.i2r", Args{"ma": fm(l.CurrentA*1000, 0), "r": f.Value})
						out[i].Assumed = true
					}
				}
			}
		}
	}
	return out
}

func thermalFindings(th *ThermalResult, sc Scenario) []Finding {
	var fs []Finding
	var cooked []string // passive parts overheated by their neighbours
	worstCooked := 0.0
	for _, p := range th.Parts {
		x, y := at(p.X, p.Y)
		self := p.PowerW > 0.005
		switch {
		case p.MarginC < 0 && !self:
			cooked = append(cooked, fmt.Sprintf("%s %.0f°C/%.0f°C", p.Ref, p.BoardC, p.MaxTempC))
			worstCooked = math.Max(worstCooked, p.BoardC)
		case p.Socketed && self && p.MarginC < 15:
			// The header contact is a guess, and so may be the current (a peak): worth measuring.
			code, sev := "thermal.module", SevInfo
			if !p.Assumed {
				code, sev = "thermal.module.set", SevWarning
			}
			fd := newFinding("thermal.module."+p.Ref, code, "thermal", sev, Args{"ref": p.Ref, "tj": fm(p.JunctionC, 0), "max": fm(p.MaxTempC, 0), "w": fm(p.PowerW, 2), "tb": fm(p.BoardC, 0)})
			fd.Refs, fd.X, fd.Y, fd.Value, fd.Limit = []string{p.Ref}, x, y, p.JunctionC, p.MaxTempC
			fs = append(fs, fd)
		case p.MarginC < 0:
			fd := newFinding("thermal.over."+p.Ref, "thermal.over", "thermal", SevError, Args{"ref": p.Ref, "tj": fm(p.JunctionC, 0), "max": fm(p.MaxTempC, 0), "w": fm(p.PowerW, 2), "tb": fm(p.BoardC, 1), "amb": fm(sc.AmbientC, 0)})
			fd.Refs, fd.X, fd.Y, fd.Value, fd.Limit = []string{p.Ref}, x, y, p.JunctionC, p.MaxTempC
			fs = append(fs, fd)
		case p.MarginC < 15 && self:
			fd := newFinding("thermal.margin."+p.Ref, "thermal.margin", "thermal", SevWarning, Args{"ref": p.Ref, "margin": fm(p.MarginC, 0), "tj": fm(p.JunctionC, 1), "max": fm(p.MaxTempC, 0), "w": fm(p.PowerW, 2)})
			fd.Refs, fd.X, fd.Y, fd.Value, fd.Limit = []string{p.Ref}, x, y, p.JunctionC, p.MaxTempC
			fs = append(fs, fd)
		}
	}
	if len(cooked) > 0 {
		refs := make([]string, 0, len(cooked))
		for _, c := range cooked {
			refs = append(refs, strings.Fields(c)[0])
		}
		fd := newFinding("thermal.neighbours", "thermal.neighbours", "thermal", SevError, Args{"n": fi(len(cooked)), "list": list(cooked)})
		fd.Refs, fd.Value = refs, worstCooked
		fs = append(fs, fd)
	}
	if th.MaxC-th.AmbientC > 40 {
		x, y := at(th.MaxAt.X, th.MaxAt.Y)
		fd := newFinding("thermal.board", "thermal.board", "thermal", SevWarning, Args{"rise": fm(th.MaxC-th.AmbientC, 0), "max": fm(th.MaxC, 1)})
		fd.X, fd.Y = x, y
		fs = append(fs, fd)
	}
	return fs
}

// milli writes amps as mA, with a decimal only for small currents.
func milli(a float64) string {
	if a > 0 && a < 0.01 {
		return fm(a*1000, 1)
	}
	return fm(a*1000, 0)
}

// normalize makes empty lists encode as [] (not null) for API clients.
func (r *Report) normalize() { EmptySlices(r) }

// EmptySlices replaces every nil slice reachable from the pointer v with an empty one, so the
// JSON has [] where the web UI expects a list. Fields tagged omitempty are still left out.
func EmptySlices(v any) { emptySlices(reflect.ValueOf(v)) }

func emptySlices(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			emptySlices(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Field(i); f.CanSet() {
				emptySlices(f)
			}
		}
	case reflect.Slice:
		if v.IsNil() {
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		}
		switch v.Type().Elem().Kind() {
		case reflect.Struct, reflect.Pointer, reflect.Slice:
			for i := range v.Len() {
				emptySlices(v.Index(i))
			}
		}
	}
}

func sortFindings(fs []Finding) {
	rank := map[string]int{SevError: 0, SevWarning: 1, SevInfo: 2}
	sort.SliceStable(fs, func(i, j int) bool {
		if rank[fs[i].Severity] != rank[fs[j].Severity] {
			return rank[fs[i].Severity] < rank[fs[j].Severity]
		}
		return fs[i].Category < fs[j].Category
	})
}

func score(fs []Finding) Score {
	s := Score{}
	for _, f := range fs {
		switch f.Severity {
		case SevError:
			s.Errors++
		case SevWarning:
			s.Warnings++
		default:
			s.Infos++
		}
	}
	s.Score = max(0, 100-15*s.Errors-4*s.Warnings-s.Infos)
	switch {
	case s.Errors > 0:
		s.Verdict = "fail"
	case s.Warnings > 0:
		s.Verdict = "review"
	default:
		s.Verdict = "pass"
	}
	return s
}

func boardInfo(b *kicad.Board) BoardInfo {
	bi := BoardInfo{Version: b.Version, WidthMM: round(b.BBox.W(), 3), HeightMM: round(b.BBox.H(), 3), ThicknessMM: b.Thickness, CopperLayers: b.CopperLayers,
		Footprints: len(b.Footprints), Pads: len(b.Pads()), Tracks: len(b.Tracks), Vias: len(b.Vias), Zones: len(b.Zones), Nets: b.Nets, BBox: b.BBox, Outline: b.Outline, Warnings: b.Warnings}
	for _, f := range b.Footprints {
		bi.Parts = append(bi.Parts, PartGeo{Ref: f.Ref, Value: f.Value, Lib: f.Lib, Layer: f.Layer, Box: f.Courtyard, X: f.At.X, Y: f.At.Y})
	}
	for _, t := range b.Tracks {
		bi.TrackGeo = append(bi.TrackGeo, TrackGeo{A: t.A, B: t.B, W: t.Width, Layer: t.Layer, Net: t.Net})
	}
	return bi
}

func pt(x, y float64) geom.Pt { return geom.Pt{X: x, Y: y} }
