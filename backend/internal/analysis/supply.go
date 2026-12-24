package analysis

import (
	"math"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/kicad"
)

// supplyTree works out how much current each rail carries, following it upstream:
// a 3V3 LDO loads the 5 V buck that feeds it, and the buck loads the fuse and
// battery connector in front of it.
type supplyTree struct {
	conv  []Regulator
	loadA map[string]float64 // direct load current per net
	volt  map[string]float64
	feeds map[string]int // converters per output net (parallel feeds share the current)
	memo  map[string]float64
	busy  map[string]bool
}

func newSupplyTree(sc Scenario) *supplyTree {
	t := &supplyTree{loadA: map[string]float64{}, volt: map[string]float64{}, feeds: map[string]int{}, memo: map[string]float64{}, busy: map[string]bool{}}
	t.conv = append(append(t.conv, sc.Regulators...), moduleLDOs(sc)...)
	for _, l := range sc.Loads {
		if l.Net != "" {
			t.loadA[l.Net] += l.CurrentA
		}
	}
	for _, r := range sc.Rails {
		t.volt[r.Net] = r.Voltage
	}
	for _, c := range t.conv {
		t.feeds[c.OutNet]++
	}
	return t
}

// moduleLDOs returns the 3V3 regulator on each plug-in board that supplies the 3V3 rail:
// what the carrier board takes from 3V3 is drawn from the module's VIN pin.
func moduleLDOs(sc Scenario) []Regulator {
	var out []Regulator
	for _, m := range sc.Modules {
		if m.VinNet == "" || m.V3Net == "" || m.VinNet == m.V3Net {
			continue
		}
		for _, r := range sc.Rails {
			if r.Net != m.V3Net {
				continue
			}
			for _, s := range r.Source {
				if contains(m.Refs, strings.SplitN(s, ".", 2)[0]) {
					out = append(out, Regulator{Ref: strings.SplitN(m.VinPin, ".", 2)[0], InNet: m.VinNet, OutNet: m.V3Net, ReturnNet: m.GndNet, Type: "linear"})
					break
				}
			}
		}
	}
	return out
}

// draw is the total current taken from a net by loads and downstream converters.
func (t *supplyTree) draw(net string) float64 {
	if v, ok := t.memo[net]; ok {
		return v
	}
	if t.busy[net] { // a loop in the scenario: do not count it twice
		return 0
	}
	t.busy[net] = true
	a := t.loadA[net]
	for _, c := range t.conv {
		if c.InNet == net && c.InNet != c.OutNet {
			a += t.input(c)
		}
	}
	delete(t.busy, net)
	t.memo[net] = a
	return a
}

// output is the current a converter delivers.
func (t *supplyTree) output(c Regulator) float64 {
	return t.draw(c.OutNet) / math.Max(1, float64(t.feeds[c.OutNet]))
}

// input is the current a converter takes from its input net.
func (t *supplyTree) input(c Regulator) float64 {
	iout := t.output(c)
	if vin := t.volt[c.InNet]; c.Type == "switching" && vin > 0 {
		return t.volt[c.OutNet]*iout/(efficiency(c)*vin) + c.QuiescentA
	}
	return iout + c.QuiescentA
}

func efficiency(c Regulator) float64 {
	if c.Efficiency > 0 {
		return c.Efficiency
	}
	return 0.85
}

// passRon is the on-resistance of a pass element.
func passRon(c Regulator) float64 {
	if c.RonOhm == 0 && c.DropV == 0 {
		return 0.05
	}
	return c.RonOhm
}

// passDrop is the voltage lost across a pass element at a current.
func passDrop(c Regulator, amps float64) float64 { return c.DropV + amps*passRon(c) }

// solveOrder sorts nets so that a rail behind a pass element comes after the rail feeding it.
func (t *supplyTree) solveOrder(names []string) []string {
	var out []string
	done := map[string]bool{}
	var visit func(string)
	visit = func(n string) {
		if done[n] {
			return
		}
		done[n] = true
		for _, c := range t.conv {
			if c.Type == "switch" && c.OutNet == n && contains(names, c.InNet) {
				visit(c.InNet)
			}
		}
		out = append(out, n)
	}
	for _, n := range names {
		visit(n)
	}
	return out
}

// outputPads are the pads where a rail source feeds its net. A switching regulator named as
// the source delivers its current through the inductor; its own pin on the output net is
// only the feedback input. An explicit pin ("U1.3") is taken as given.
func outputPads(b *kicad.Board, regs []Regulator, spec, net string) []*kicad.Pad {
	for _, r := range regs {
		if r.Ref != spec || r.OutNet != net || r.Type != "switching" {
			continue
		}
		u := b.FootprintByRef(r.Ref)
		if u == nil {
			break
		}
		sw := map[string]bool{}
		for _, p := range u.Pads {
			if p.Net != "" && p.Net != net && p.Net != r.InNet && !IsGround(p.Net) {
				sw[p.Net] = true
			}
		}
		var out []*kicad.Pad
		for _, f := range b.Footprints {
			if bom.Prefix(f.Ref) != "L" || f.DNP {
				continue
			}
			onSW := false
			for _, p := range f.Pads {
				onSW = onSW || sw[p.Net]
			}
			if onSW {
				out = append(out, padsOf(b, f.Ref, net)...)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return padsOf(b, spec, net)
}

// inferPassElements adds the fuse, reverse-polarity FET or diode in front of each rail as a
// pass element, so the copper and parts between the connector and the rail carry its current.
func (sc *Scenario) inferPassElements(b *kicad.Board, padsOnNet map[string][]*kicad.Pad) {
	have := map[string]bool{}
	for _, r := range sc.Rails {
		have[r.Net] = true
	}
	fed := map[string]bool{}
	for _, r := range sc.Regulators {
		fed[r.OutNet] = true
	}
	for i := 0; i < len(sc.Rails); i++ { // sc.Rails grows while walking upstream
		r := sc.Rails[i]
		if IsGround(r.Net) || fed[r.Net] || len(r.Source) != 1 {
			continue
		}
		ref := strings.SplitN(r.Source[0], ".", 2)[0]
		f := b.FootprintByRef(ref)
		if f == nil || f.DNP || !isSeriesPart(f) {
			continue
		}
		in := passInput(b, f, r.Net, fed)
		if in == "" {
			continue
		}
		if !have[in] {
			src, _ := guessSource(padsOnNet[in], b, sc.Regulators, in)
			if len(src) == 0 || src[0] == ref {
				continue
			}
			sc.Rails = append(sc.Rails, Rail{Net: in, Voltage: r.Voltage, Source: src, MaxDropPct: 5, Assumed: true})
			have[in] = true
			sc.assume("assumed.rail", Args{"net": in, "v": fm(r.Voltage, 1), "src": strings.Join(src, ",")})
		}
		vin := 0.0
		for _, q := range sc.Rails {
			if q.Net == in {
				vin = q.Voltage
			}
		}
		if math.Abs(vin-r.Voltage) > 0.2*r.Voltage {
			continue // not the same supply
		}
		g := Regulator{Ref: ref, InNet: in, OutNet: r.Net, Type: "switch"}
		switch bom.Prefix(f.Ref) {
		case "D":
			g.DropV = 0.4 // Schottky; applySpecs puts in the datasheet value
			sc.assume("assumed.passdiode", Args{"ref": ref, "in": in, "out": r.Net, "v": fm(g.DropV, 1)})
		case "R":
			g.RonOhm = bom.ParseValue("R", f.Value).Base
		case "F":
			g.RonOhm = 0.02
		case "JP":
			g.RonOhm = 0.01
		default:
			g.RonOhm = 0.05
		}
		if g.DropV == 0 {
			sc.assume("assumed.pass", Args{"ref": ref, "in": in, "out": r.Net, "ron": fm(g.RonOhm*1000, 0)})
		}
		sc.Regulators = append(sc.Regulators, g)
		fed[r.Net] = true
	}
}

// passInput finds the net on the supply side of a series part whose output is net.
// fed are the nets a regulator supplies.
func passInput(b *kicad.Board, f *kicad.Footprint, net string, fed map[string]bool) string {
	best, bestRank := "", 0
	for _, p := range f.Pads {
		n := p.Net
		if n == "" || n == net || n == best || IsGround(n) || strings.HasPrefix(n, "unconnected-") {
			continue
		}
		rank := 0
		if fed[n] && IsPowerNet(n) {
			rank = 2
		}
		for _, g := range b.Footprints {
			if g == f || len(padsOf(b, g.Ref, n)) == 0 {
				continue
			}
			if isPowerConnector(g) {
				rank = 3
				break
			}
			if isSeriesPart(g) && len(padsOf(b, g.Ref, net)) == 0 && traceToConnector(b, g, n, 3) != nil {
				rank = max(rank, 1)
				if IsPowerNet(n) {
					rank = 2
				}
			}
		}
		if rank > bestRank {
			best, bestRank = n, rank
		}
	}
	return best
}
