package analysis

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/kicad"
)

// parts.json is the part library: figures from manufacturers' datasheets, built into the program. Its
// fields are described at PartSpec and in the README.
//
//go:embed parts.json
var partsJSON []byte

// PartSpec holds figures from a manufacturer's datasheet. Limits (maximum values) are used where the
// datasheet gives them; Note states the conditions. Add a part only with its datasheet at hand.
type PartSpec struct {
	Part    string `json:"part"`
	Maker   string `json:"maker"`
	URL     string `json:"url"`
	Match   string `json:"match"`   // regular expression for one whole word of the value on the PCB
	Package string `json:"package"` // regular expression found in the footprint name or value; "" is any
	Note    string `json:"note"`

	VF []struct { // diode: maximum forward voltage at 25 °C, by rising current
		A float64 `json:"a"`
		V float64 `json:"v"`
	} `json:"vf"`
	Ron []struct { // FET: maximum on-resistance by rising |VGS|; a fuse has one entry at 0
		VGS float64 `json:"vgs"`
		Ohm float64 `json:"ohm"`
	} `json:"ron"`
	Eff     *effCurve `json:"efficiency"`
	VRef    float64   `json:"vref"` // converter: typical feedback voltage
	MaxA    float64   `json:"maxA"` // rated current
	MaxTjC  float64   `json:"maxTjC"`
	ThetaJB float64   `json:"thetaJB"` // junction to board, or to lead where only that is given
	LoadA   float64   `json:"loadA"`   // supply current
	Similar bool      `json:"similar"` // the PCB names a type, not a part: a typical part of that type

	name, pkg *regexp.Regexp
}

// effCurve is converter efficiency at each input voltage, for loads of 10, 20 … 100 % of ratedA.
type effCurve struct {
	RatedA float64 `json:"ratedA"`
	Curves []struct {
		Vin float64   `json:"vin"`
		Pct []float64 `json:"pct"`
	} `json:"curves"`
}

func (e *effCurve) at(vin, amps float64) float64 {
	row := func(r []float64) float64 {
		x := math.Min(math.Max(amps/e.RatedA*10-1, 0), float64(len(r)-1))
		i := min(int(x), len(r)-2)
		return r[i] + (r[i+1]-r[i])*(x-float64(i))
	}
	cs := e.Curves
	v := math.Min(math.Max(vin, cs[0].Vin), cs[len(cs)-1].Vin)
	for i := 1; i < len(cs); i++ {
		if lo, hi := cs[i-1], cs[i]; v <= hi.Vin {
			k := (v - lo.Vin) / (hi.Vin - lo.Vin)
			return ((1-k)*row(lo.Pct) + k*row(hi.Pct)) / 100
		}
	}
	return row(cs[len(cs)-1].Pct) / 100
}

var partSpecs = mustParts(partsJSON)

func mustParts(data []byte) []*PartSpec {
	specs, err := parseParts(data)
	if err != nil { // `make desktop` and the tests check the file first
		panic("parts.json: " + err.Error())
	}
	return specs
}

// parseParts reads the library strictly: a typo must not silently drop a figure.
func parseParts(data []byte) ([]*PartSpec, error) {
	var file struct {
		Parts []*PartSpec `json:"parts"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			return nil, fmt.Errorf("line %d: %w", 1+bytes.Count(data[:syn.Offset], []byte("\n")), err)
		}
		return nil, err
	}
	seen := map[string]bool{}
	for i, s := range file.Parts {
		if s == nil {
			return nil, fmt.Errorf("part %d is null", i+1)
		}
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("part %d (%q): %w", i+1, s.Part, err)
		}
		if seen[s.Part] {
			return nil, fmt.Errorf("part %q is listed twice", s.Part)
		}
		seen[s.Part] = true
	}
	return file.Parts, nil
}

func (s *PartSpec) check() (err error) {
	if s.Part == "" || s.Maker == "" || s.Match == "" {
		return errors.New("part, maker and match are required")
	}
	if !strings.HasPrefix(s.URL, "https://") && !strings.HasPrefix(s.URL, "http://") {
		return errors.New("url must link to the datasheet")
	}
	if s.name, err = regexp.Compile(`(?i)^(?:` + s.Match + `)$`); err != nil {
		return fmt.Errorf("match: %w", err)
	}
	if s.pkg, err = regexp.Compile(`(?i)` + s.Package); err != nil {
		return fmt.Errorf("package: %w", err)
	}
	if s.MaxA < 0 || s.MaxTjC < 0 || s.ThetaJB < 0 || s.LoadA < 0 || s.VRef < 0 {
		return errors.New("figures cannot be negative")
	}
	for i, p := range s.VF {
		if p.A <= 0 || p.V <= 0 || p.V > 5 || i > 0 && p.A <= s.VF[i-1].A {
			return fmt.Errorf("vf[%d]: need volts (0–5) at rising currents", i)
		}
	}
	for i, p := range s.Ron {
		if p.VGS < 0 || p.Ohm <= 0 || p.Ohm > 100 || i > 0 && p.VGS <= s.Ron[i-1].VGS {
			return fmt.Errorf("ron[%d]: need ohms (not mΩ) at rising vgs", i)
		}
	}
	if e := s.Eff; e != nil {
		if e.RatedA <= 0 || len(e.Curves) == 0 {
			return errors.New("efficiency: ratedA and curves are required")
		}
		for i, c := range e.Curves {
			if len(c.Pct) != 10 || c.Vin <= 0 || i > 0 && c.Vin <= e.Curves[i-1].Vin {
				return fmt.Errorf("efficiency.curves[%d]: need 10 values (10…100 %% load) at rising vin", i)
			}
			for _, v := range c.Pct {
				if v <= 1 || v > 100 {
					return fmt.Errorf("efficiency.curves[%d]: %g is not a percentage", i, v)
				}
			}
		}
	}
	return nil
}

var (
	valueSepRe     = regexp.MustCompile(`[\s/,;|()]+`)
	decimalCommaRe = regexp.MustCompile(`(\d),(\d)`)
)

// valueWords splits a value such as "SS14 / B5819W" into upper-case words. "T6,3A" is one word: T6.3A.
func valueWords(f *kicad.Footprint) []string {
	return valueSepRe.Split(decimalCommaRe.ReplaceAllString(strings.ToUpper(f.Value), "$1.$2"), -1)
}

// specFor finds the datasheet figures for a part. The value must name the part and the footprint must be
// its package; "SS14 / B5819W" on SOD-123 can only be the B5819W. Two possible parts mean none.
func specFor(f *kicad.Footprint) *PartSpec {
	if f == nil {
		return nil
	}
	words := valueWords(f)
	var found *PartSpec
	for _, s := range partSpecs {
		if !s.pkg.MatchString(f.Lib + " " + f.Value) {
			continue
		}
		for _, w := range words {
			if s.name.MatchString(w) {
				if found != nil && found != s {
					return nil
				}
				found = s
			}
		}
	}
	return found
}

// vf is the largest forward voltage at a current: on a logarithmic current scale between the datasheet's
// points, and never below the first one.
func (s *PartSpec) vf(amps float64) (float64, bool) {
	if s == nil || len(s.VF) == 0 || amps > s.VF[len(s.VF)-1].A {
		return 0, false
	}
	for i, p := range s.VF {
		if amps <= p.A {
			if i == 0 {
				return p.V, true
			}
			q := s.VF[i-1]
			return q.V + (p.V-q.V)*math.Log(amps/q.A)/math.Log(p.A/q.A), true
		}
	}
	return 0, false
}

// ron is the largest on-resistance that holds at a gate drive of vgs volts.
func (s *PartSpec) ron(vgs float64) (float64, bool) {
	r, ok := 0.0, false
	if s != nil {
		for _, p := range s.Ron {
			if vgs >= p.VGS {
				r, ok = p.Ohm, true
			}
		}
	}
	return r, ok
}

// lowSideRon is the on-resistance of a transistor an MCU switches from a 3.3 V pin.
func lowSideRon(f *kicad.Footprint) float64 {
	if r, ok := specFor(f).ron(3.3); ok {
		return r
	}
	return fetRon
}

// specValue is what the datasheet says for a converter in this circuit.
func specValue(b *kicad.Board, t *supplyTree, r Regulator) (float64, bool) {
	s := specFor(b.FootprintByRef(r.Ref))
	if s == nil {
		return 0, false
	}
	switch {
	case r.Type == "switching" && s.Eff != nil:
		return round(s.Eff.at(t.volt[r.InNet], t.output(r)), 3), true
	case r.Type == "switch" && bom.Prefix(r.Ref) == "D":
		v, ok := s.vf(t.output(r))
		return round(v, 3), ok
	case r.Type == "switch":
		return s.ron(t.volt[r.InNet]) // a reverse-polarity FET sees the whole rail on its gate
	}
	return 0, false
}

// applySpecs replaces the generic figures of inferred converters by those of their datasheets.
func (sc *Scenario) applySpecs(b *kicad.Board) {
	for range 2 { // a converter's loss changes the current in front of it
		t := newSupplyTree(*sc)
		for i := range sc.Regulators {
			r := &sc.Regulators[i]
			v, ok := specValue(b, t, *r)
			if !ok {
				continue
			}
			switch {
			case r.Type == "switching":
				r.Efficiency = v
			case r.DropV > 0:
				r.DropV = v
				sc.reassume("assumed.passdiode", r.Ref, "v", fm(v, 2))
			default:
				r.RonOhm = v
				sc.reassume("assumed.pass", r.Ref, "ron", fm(v*1000, 0))
			}
		}
	}
	for i := range sc.Rails {
		r := &sc.Rails[i]
		if !r.Assumed || r.MaxCurrentA > 0 || len(r.Source) != 1 || IsGround(r.Net) {
			continue
		}
		r.MaxCurrentA, _, _, _ = ratedCurrent(b.FootprintByRef(r.Source[0]))
	}
}

// ratedCurrent is the rated current of the part that feeds a rail: from parts.json, else from KiCad.
func ratedCurrent(f *kicad.Footprint) (amps float64, source, part, url string) {
	if s := specFor(f); s != nil && s.MaxA > 0 {
		return s.MaxA, "datasheet", s.Maker + " " + s.Part, s.URL
	}
	if p := installedKicad().find(f); p != nil && p.ratedA > 0 {
		return p.ratedA, "kicad", p.name, p.url
	}
	return 0, "", "", ""
}

// reassume corrects a figure in an assumption already listed.
func (sc *Scenario) reassume(code, ref, key, val string) {
	for i, m := range sc.AssumedMsgs {
		if m.Code == code && m.Args["ref"] == ref {
			m.Args[key] = val
			sc.Assumed[i] = msgText(code, m.Args)
		}
	}
}

// Param is one part figure the simulation used and where it came from.
type Param struct {
	Ref    string  `json:"ref"`
	Kind   string  `json:"kind"` // current | rated | efficiency | ron | vf | tjmax | theta
	Value  float64 `json:"value"`
	Source string  `json:"source"` // datasheet | similar | kicad | assumed | user
	Part   string  `json:"part,omitempty"`
	URL    string  `json:"url,omitempty"`
}

// paramsUsed lists the figures behind the result, so the reader knows which ones to replace.
func paramsUsed(b *kicad.Board, sc Scenario, th *ThermalResult) []Param {
	var out []Param
	add := func(ref, kind string, v float64, src string, s *PartSpec) {
		p := Param{Ref: ref, Kind: kind, Value: v, Source: src}
		if src == "datasheet" {
			p.Part, p.URL = s.Maker+" "+s.Part, s.URL
			if s.Similar {
				p.Source = "similar"
			}
		} else if k := installedKicad().find(b.FootprintByRef(ref)); src == "assumed" && k != nil {
			p.Part, p.URL = k.name, k.url // where to look the figure up
		}
		out = append(out, p)
	}
	for _, l := range sc.Loads {
		s := specFor(b.FootprintByRef(l.Ref))
		switch {
		case s != nil && s.LoadA > 0 && math.Abs(l.CurrentA-s.LoadA) < 1e-9:
			add(l.Ref, "current", l.CurrentA, "datasheet", s)
		case l.Assumed:
			add(l.Ref, "current", l.CurrentA, "assumed", nil)
		default:
			add(l.Ref, "current", l.CurrentA, "user", nil)
		}
	}
	rated := map[string]bool{}
	for _, r := range sc.Rails {
		if len(r.Source) != 1 || r.MaxCurrentA <= 0 || rated[r.Source[0]] {
			continue
		}
		amps, src, part, url := ratedCurrent(b.FootprintByRef(r.Source[0]))
		if amps != r.MaxCurrentA {
			continue // the user's figure, or what a dev board leaves for others
		}
		rated[r.Source[0]] = true
		if s := specFor(b.FootprintByRef(r.Source[0])); src == "datasheet" && s.Similar {
			src = "similar"
		}
		out = append(out, Param{Ref: r.Source[0], Kind: "rated", Value: amps, Source: src, Part: part, URL: url})
	}
	t := newSupplyTree(sc)
	for _, r := range sc.Regulators {
		kind, v := "", 0.0
		var generic []float64
		switch {
		case r.Type == "switching":
			kind, v, generic = "efficiency", efficiency(r), []float64{0.85}
		case r.Type == "switch" && r.DropV > 0:
			kind, v, generic = "vf", r.DropV, []float64{0.4}
		case r.Type == "switch":
			kind, v, generic = "ron", passRon(r), []float64{0.05, 0.02, 0.01}
		default:
			continue
		}
		src := "user"
		want, ok := specValue(b, t, r)
		if ok && math.Abs(want-v) <= 0.02*want { // the working point may have moved a little
			src = "datasheet"
		}
		for _, g := range generic {
			if math.Abs(g-v) < 1e-9 && !(ok && math.Abs(want-v) < 1e-9) {
				src = "assumed"
			}
		}
		add(r.Ref, kind, v, src, specFor(b.FootprintByRef(r.Ref)))
	}
	user := map[string]PartThermal{}
	for _, p := range sc.Parts {
		user[p.Ref] = p
	}
	for _, p := range th.Parts {
		if p.PowerW <= 0.005 {
			continue
		}
		f := b.FootprintByRef(p.Ref)
		s := specFor(f)
		theta, _ := partThermal(f)
		src := func(given bool, spec float64) string {
			if given {
				return "user"
			}
			if s != nil && spec > 0 {
				return "datasheet"
			}
			return "assumed"
		}
		var ds, dt float64
		if s != nil {
			ds, dt = s.MaxTjC, s.ThetaJB
		}
		if o := user[p.Ref].ThetaJB; o > 0 {
			theta = o
		}
		add(p.Ref, "tjmax", p.MaxTempC, src(user[p.Ref].MaxTempC > 0, ds), s)
		add(p.Ref, "theta", theta, src(user[p.Ref].ThetaJB > 0, dt), s)
	}
	return out
}

// partThermal is a part's thermal resistance to the board and its temperature limit: from its datasheet
// where known, else typical for the package.
func partThermal(f *kicad.Footprint) (theta, maxC float64) {
	theta, maxC = defaultThermal(f)
	if s := specFor(f); s != nil {
		if s.ThetaJB > 0 {
			theta = s.ThetaJB
		}
		if s.MaxTjC > 0 {
			maxC = s.MaxTjC
		}
	}
	return theta, maxC
}
