package analysis

import (
	"math"
	"sort"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/kicad"
)

// coverageFindings lists the parts of the power tree the simulation knows nothing about. Each is a
// warning: a board must not get "pass" on the strength of something that was never simulated.
func coverageFindings(b *kicad.Board, sc Scenario) []Finding {
	var fs []Finding
	add := func(id, code, sev string, a Args, refs ...string) {
		fd := newFinding(id, code, "power", sev, a)
		fd.Refs = refs
		if f := b.FootprintByRef(refs[0]); f != nil {
			fd.X, fd.Y = at(f.At.X, f.At.Y)
		}
		fs = append(fs, fd)
	}
	conv, volt, loaded, source := map[string]bool{}, map[string]float64{}, map[string]bool{}, map[string]bool{}
	for _, r := range sc.Regulators {
		conv[r.Ref] = true
	}
	for _, r := range sc.Rails {
		volt[r.Net] = r.Voltage
		for _, s := range r.Source {
			source[refOf(s)] = true
		}
	}
	for _, l := range sc.Loads {
		loaded[l.Ref+"\x00"+l.Net] = true
	}
	for _, m := range sc.Modules {
		for _, r := range m.Refs {
			source[r] = true
		}
	}

	// converters without a known output
	for _, f := range b.Footprints {
		if !f.DNP && isConverterRef(f.Ref) && isRegulator(f) && !conv[f.Ref] {
			add("cover.reg."+f.Ref, "cover.reg", SevWarning, Args{"ref": f.Ref, "value": f.Value}, f.Ref)
		}
	}
	for _, r := range sc.Regulators {
		if r.Type == "switch" || b.FootprintByRef(r.Ref) == nil {
			continue
		}
		if volt[r.OutNet] <= 0 {
			add("cover.voltage."+r.Ref, "cover.voltage", SevWarning, Args{"ref": r.Ref, "net": r.OutNet}, r.Ref)
			continue
		}
		// the resistors on the board against the voltage used for the rail
		if v, ok := dividerVoltage(b, b.FootprintByRef(r.Ref), r.OutNet); ok && math.Abs(v-volt[r.OutNet]) > 0.07*volt[r.OutNet] {
			add("power.divider."+r.Ref, "power.divider", SevWarning, Args{"ref": r.Ref, "net": r.OutNet, "v": fm(v, 2), "rail": fm(volt[r.OutNet], 2)}, r.Ref)
		}
	}

	// connectors that feed something off the board with an unknown current
	for _, r := range sc.Rails {
		if IsGround(r.Net) || r.Voltage <= 0 {
			continue
		}
		var refs []string
		for _, f := range b.Footprints {
			if !f.DNP && isOffBoard(f) && hasPadOn(f, r.Net) && !source[f.Ref] && !isPowerConnector(f) && !loaded[f.Ref+"\x00"+r.Net] {
				refs = append(refs, f.Ref)
			}
		}
		if len(refs) > 0 {
			sort.Strings(refs)
			add("cover.outlet."+r.Net, "cover.outlet", SevWarning, Args{"net": r.Net, "list": list(refs)}, refs...)
		}
	}
	return fs
}

// droppedLoads names the parts that would draw current by default but are missing from the user's loads:
// giving any load replaces the whole inferred list.
func droppedLoads(b *kicad.Board, given Scenario, sc Scenario) []Finding {
	if len(given.Loads) == 0 {
		return nil
	}
	has := map[string]bool{}
	for _, l := range sc.Loads {
		has[l.Ref] = true
	}
	var refs []string
	for _, g := range AutoComplete(Scenario{}, b).Loads {
		if !has[g.Ref] && !contains(refs, g.Ref) {
			refs = append(refs, g.Ref)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	sort.Strings(refs)
	fd := newFinding("cover.dropped", "cover.dropped", "power", SevInfo, Args{"list": list(refs)})
	fd.Refs = refs
	return []Finding{fd}
}

// refOf is the part a rail source names: "J1" for both "J1" and "J1.1".
func refOf(source string) string {
	ref, _, _ := strings.Cut(source, ".")
	return ref
}

func isConverterRef(ref string) bool {
	switch bom.Prefix(ref) {
	case "U", "PS", "VR":
		return true
	}
	return false
}
