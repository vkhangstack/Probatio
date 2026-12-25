package analysis

import (
	"math"

	"boardcheck/internal/bom"
	"boardcheck/internal/kicad"
)

// catchVf is the forward voltage assumed for a buck's catch diode when its datasheet is not known.
const catchVf = 0.5

func hasPadOn(f *kicad.Footprint, net string) bool {
	for _, p := range f.Pads {
		if p.Net == net {
			return true
		}
	}
	return false
}

// buckOutput follows a switching regulator through its inductor: pin SW → L → output. This finds outputs
// whose net name says nothing ("/VSERVO_A"). sw and out are "" when there is no single such path, as in a
// boost converter, where the inductor sits on the input.
func buckOutput(b *kicad.Board, u *kicad.Footprint, in string) (sw, out string) {
	pins := map[string]bool{}
	for _, p := range u.Pads {
		if isUsedNet(p.Net) && p.Net != in && !IsGround(p.Net) {
			pins[p.Net] = true
		}
	}
	for _, l := range b.Footprints {
		if bom.Prefix(l.Ref) != "L" || l.DNP {
			continue
		}
		nets := map[string]bool{}
		for _, p := range l.Pads {
			if isUsedNet(p.Net) {
				nets[p.Net] = true
			}
		}
		if len(nets) != 2 {
			continue
		}
		var a, z string
		for n := range nets {
			// Both ends can touch the chip, as the feedback pin may sit on the output net.
			if pins[n] && !IsPowerNet(n) && a == "" {
				a = n
			} else {
				z = n
			}
		}
		if a == "" || z == "" || z == in || IsGround(z) {
			continue
		}
		if pins[z] && !IsPowerNet(z) { // both ends on the chip: the output is the end with no catch diode
			switch da, dz := catchDiode(b, a) != nil, catchDiode(b, z) != nil; {
			case da == dz:
				return "", ""
			case dz:
				a, z = z, a
			}
		}
		if out != "" && out != z {
			return "", "" // several outputs
		}
		sw, out = a, z
	}
	return sw, out
}

// catchDiode is the diode from ground to a switch node; nil for a synchronous converter.
func catchDiode(b *kicad.Board, sw string) *kicad.Footprint {
	for _, f := range b.Footprints {
		if bom.Prefix(f.Ref) == "D" && !f.DNP && isSeriesPart(f) && hasPadOn(f, sw) && hasGround(f) {
			return f
		}
	}
	return nil
}

// dividerVoltage is the output voltage set by the feedback divider: Vref·(1 + Rtop/Rbottom).
// It needs the reference voltage from the part library.
func dividerVoltage(b *kicad.Board, u *kicad.Footprint, out string) (float64, bool) {
	s := specFor(u)
	if s == nil || s.VRef == 0 {
		return 0, false
	}
	for _, p := range u.Pads {
		if !isUsedNet(p.Net) || p.Net == out || IsGround(p.Net) {
			continue
		}
		top, bottom := 0.0, 0.0 // conductances: resistors may be in parallel
		for _, r := range b.Footprints {
			if bom.Prefix(r.Ref) != "R" || r.DNP || !hasPadOn(r, p.Net) {
				continue
			}
			ohm := bom.ParseValue("R", r.Value).Base
			if ohm <= 0 {
				continue
			}
			if hasPadOn(r, out) {
				top += 1 / ohm
			} else if hasGround(r) {
				bottom += 1 / ohm
			}
		}
		if top > 0 && bottom > 0 {
			return s.VRef * (1 + bottom/top), true
		}
	}
	return 0, false
}

// outputVoltage is the voltage of a converter's output: from the net name, else from the feedback divider.
func outputVoltage(b *kicad.Board, r Regulator) (float64, bool) {
	if v, ok := NetVoltage(r.OutNet); ok && v > 0 {
		return v, true
	}
	if u := b.FootprintByRef(r.Ref); u != nil {
		return dividerVoltage(b, u, r.OutNet)
	}
	return 0, false
}

// catchLoss is the heat in a buck's catch diode, which conducts while the switch is off.
type catchLoss struct {
	powerW, amps, vf, offPct float64
}

// catchLosses returns the loss per catch diode, and how much of each converter's loss that is.
func catchLosses(b *kicad.Board, sc Scenario) (diode map[string]catchLoss, share map[string]float64) {
	diode, share = map[string]catchLoss{}, map[string]float64{}
	t := newSupplyTree(sc)
	for _, r := range sc.Regulators {
		u := b.FootprintByRef(r.Ref)
		vin, vout := t.volt[r.InNet], t.volt[r.OutNet]
		if r.Type != "switching" || u == nil || vout <= 0 || vout >= vin {
			continue
		}
		sw, out := buckOutput(b, u, r.InNet)
		if out != r.OutNet {
			continue
		}
		d := catchDiode(b, sw)
		if d == nil {
			continue
		}
		amps, off := t.output(r), 1-vout/vin
		vf, ok := specFor(d).vf(amps)
		if !ok {
			vf = catchVf
		}
		// The converter's efficiency covers the diode too, so it cannot lose more than that.
		w := math.Min(vf*amps*off, vout*amps*(1/efficiency(r)-1))
		for _, p := range sc.Parts {
			if p.Ref == d.Ref && p.PowerW != nil {
				w = *p.PowerW
			}
		}
		diode[d.Ref] = catchLoss{powerW: w, amps: amps, vf: vf, offPct: off * 100}
		share[r.Ref] = w
	}
	return diode, share
}
