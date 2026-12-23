package analysis

import (
	"math"
	"sort"

	"boardcheck/internal/fwsim"
	"boardcheck/internal/kicad"
)

// fetRon is the assumed on-resistance of a switching transistor. Set the part's power in the
// scenario to replace it.
const fetRon = 0.05

// heatLoads are the load currents that make heat. A load switched by PWM has the scenario's
// current only while it is on, so its average is I·D and its RMS value I·√D.
type heatLoads struct {
	avg, rms Scenario
	duty     map[string]float64 // transistor → duty (0..1), only where the firmware sets it by PWM
}

// firmwareHeat scales the loads by the highest PWM duty the firmware reached on each
// transistor. Anything uncertain keeps its full current: a firmware that crashed or reset,
// a pin that was never driven, and high-side switches, whose gate may be active low.
func firmwareHeat(b *kicad.Board, sc Scenario, fw *fwsim.Result) heatLoads {
	h := heatLoads{avg: sc, rms: sc, duty: map[string]float64{}}
	if fw == nil || !fw.Simulated || !fw.Started || fw.Crash != "" || fw.Reset {
		return h
	}
	pwm := map[int]float64{}
	for _, u := range fw.Pins {
		if u.Mode == "pwm" && u.PeakPct > 0 {
			pwm[u.GPIO] = math.Min(1, u.PeakPct/100)
		}
	}
	pm := firmwarePins(b, sc.Modules, fw)
	loadDuty := map[int]float64{} // index in sc.Loads
	for g, pad := range pm.pads {
		if !isUsedNet(pad.Net) {
			continue
		}
		q := transistorOn(b, pad.Net)
		if q == nil {
			continue
		}
		d, ok := pwm[g]
		if !ok || pm.inputOnly(g) || !hasGround(q) {
			d = 1
		}
		h.duty[q.Ref] = math.Max(h.duty[q.Ref], d)
		for _, i := range switchedLoads(b, sc, q) {
			loadDuty[i] = math.Max(loadDuty[i], d) // two transistors on one load: the busier one counts
		}
	}
	for ref, d := range h.duty {
		if d == 1 {
			delete(h.duty, ref)
		}
	}
	h.avg.Loads = append([]Load(nil), sc.Loads...)
	h.rms.Loads = append([]Load(nil), sc.Loads...)
	for i, d := range loadDuty {
		h.avg.Loads[i].CurrentA *= d
		h.rms.Loads[i].CurrentA *= math.Sqrt(d)
	}
	return h
}

// scaled reports whether any load is below its full current.
func (h heatLoads) scaled(sc Scenario) bool {
	for i := range sc.Loads {
		if h.avg.Loads[i].CurrentA != sc.Loads[i].CurrentA {
			return true
		}
	}
	return false
}

// describe lists the transistors and their duty for the report.
func (h heatLoads) describe() string {
	var refs []string
	for r := range h.duty {
		refs = append(refs, r)
	}
	sort.Strings(refs)
	for i, r := range refs {
		refs[i] = r + " " + fm(h.duty[r]*100, 0) + "%"
	}
	return list(refs)
}
