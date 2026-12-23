package analysis

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/kicad"
)

// FirmwareResult is the simulated firmware seen from the board.
type FirmwareResult struct {
	*fwsim.Result
	PinMap  string     `json:"pinMap,omitempty"` // part the pins were mapped through
	Outputs []FwOutput `json:"outputs"`
}

// FwOutput is one GPIO the firmware drives, or one that controls a transistor.
type FwOutput struct {
	fwsim.PinUse
	Name   string  `json:"name"`          // GPIO25 or PB3
	Pin    string  `json:"pin,omitempty"` // J2.5
	Net    string  `json:"net,omitempty"`
	Drives string  `json:"drives,omitempty"` // transistor on that net
	LoadA  float64 `json:"loadA,omitempty"`  // scenario current through the transistor when fully on
}

// GPIOPin is one ESP32 GPIO and where it lands on this board, for driving pins on the real board.
type GPIOPin struct {
	GPIO      int    `json:"gpio"`
	Pin       string `json:"pin"`              // J2.5
	Net       string `json:"net,omitempty"`    // empty when the pad is unconnected
	Drives    string `json:"drives,omitempty"` // transistor switched by this net
	InputOnly bool   `json:"inputOnly,omitempty"`
	Reserved  string `json:"reserved,omitempty"` // flash | console: the bench firmware will not touch it
}

// GPIOMap lists every GPIO the ESP32 pin map places on the board.
type GPIOMap struct {
	Source string    `json:"source"` // part the GPIO numbers were mapped through
	Pins   []GPIOPin `json:"pins"`
}

func gpioMap(b *kicad.Board, mods []Module) *GPIOMap {
	pads, source := gpioPads(b, mods)
	if pads == nil {
		return nil
	}
	m := &GPIOMap{Source: source, Pins: []GPIOPin{}}
	for g := 0; g < 40; g++ {
		pad := pads[g]
		if pad == nil {
			continue
		}
		p := GPIOPin{GPIO: g, Pin: pad.ID(), InputOnly: g >= 34}
		if isUsedNet(pad.Net) {
			p.Net = pad.Net
			if q := transistorOn(b, pad.Net); q != nil {
				p.Drives = q.Ref
			}
		}
		switch {
		case g >= 6 && g <= 11:
			p.Reserved = "flash"
		case g == 1 || g == 3:
			p.Reserved = "console"
		}
		m.Pins = append(m.Pins, p)
	}
	return m
}

// Non-GPIO positions in the pin maps.
const (
	pinNone = -1 - iota
	pinGND
	pin3V3
	pinVIN
)

// DevKit header rows, listed from the end that carries the named supply pin.
var (
	devkit30VIN = []int{pinVIN, pinGND, 13, 12, 14, 27, 26, 25, 33, 32, 35, 34, 39, 36, pinNone}
	devkit30V33 = []int{pin3V3, pinGND, 15, 2, 4, 16, 17, 5, 18, 19, 21, 3, 1, 22, 23}
	devkit38V33 = []int{pin3V3, pinNone, 36, 39, 34, 35, 32, 33, 25, 26, 27, 14, 12, pinGND, 13, 9, 10, 11, pinVIN}
	devkit38GND = []int{pinGND, 23, 22, 1, 3, 21, pinGND, 19, 18, 5, 17, 16, 4, 0, 2, 15, 8, 7, 6}
	// ESP32-WROOM-32 pads 1-38
	wroom32 = []int{pinGND, pin3V3, pinNone, 36, 39, 34, 35, 32, 33, 25, 26, 27, 14, 12, pinGND, 13, 9, 10, 11, 6, 7, 8,
		15, 2, 0, 4, 16, 17, 5, 18, 19, pinNone, 21, 3, 1, 22, 23, pinGND}
	wroomRe = regexp.MustCompile(`(?i)ESP32-WROOM-32`)
	uartRe  = regexp.MustCompile(`(?i)TX|RX|UART`)
)

// gpioPads maps GPIO numbers to board pads through a DevKit or a bare module. It returns nil
// when the board's supply and ground nets contradict the pin map.
func gpioPads(b *kicad.Board, mods []Module) (map[int]*kicad.Pad, string) {
	for _, m := range mods {
		if m.Kind != "esp32-devkit" || len(m.Refs) != 2 {
			continue
		}
		rows := [2][]*kicad.Pad{numberedPads(b.FootprintByRef(m.Refs[0])), numberedPads(b.FootprintByRef(m.Refs[1]))}
		// Orient each row by the supply pins the board connects.
		find := func(id string) (row int, atEnd bool) {
			for r, ps := range rows {
				if len(ps) > 0 && ps[0].ID() == id {
					return r, false
				}
				if len(ps) > 0 && ps[len(ps)-1].ID() == id {
					return r, true
				}
			}
			return -1, false
		}
		v3, v3End := find(m.V3Pin)
		vin, vinEnd := find(m.VinPin)
		var out map[int]*kicad.Pad
		switch {
		case m.Pins == 30 && vin >= 0:
			other := 1 - vin
			out = assign([]rowMap{{orient(rows[vin], vinEnd), devkit30VIN}, {sameEnd(rows[other], orient(rows[vin], vinEnd)), devkit30V33}})
		case m.Pins == 30 && v3 >= 0:
			other := 1 - v3
			out = assign([]rowMap{{orient(rows[v3], v3End), devkit30V33}, {sameEnd(rows[other], orient(rows[v3], v3End)), devkit30VIN}})
		case m.Pins == 38 && v3 >= 0:
			other := 1 - v3
			out = assign([]rowMap{{orient(rows[v3], v3End), devkit38V33}, {sameEnd(rows[other], orient(rows[v3], v3End)), devkit38GND}})
		}
		if out != nil {
			return out, m.Name + " (" + strings.Join(m.Refs, " + ") + ")"
		}
	}
	for _, f := range b.Footprints {
		if !wroomRe.MatchString(f.Value + " " + f.Lib) {
			continue
		}
		var row []*kicad.Pad
		for _, p := range numberedPads(f) {
			if n, _ := atoiSafe(p.Number); n == len(row)+1 {
				row = append(row, p)
			}
		}
		if len(row) >= len(wroom32) {
			if out := assign([]rowMap{{row[:len(wroom32)], wroom32}}); out != nil {
				return out, f.Ref + " (ESP32-WROOM-32)"
			}
		}
	}
	return nil, ""
}

type rowMap struct {
	pads []*kicad.Pad
	pins []int
}

func assign(rows []rowMap) map[int]*kicad.Pad {
	out := map[int]*kicad.Pad{}
	for _, r := range rows {
		if len(r.pads) != len(r.pins) {
			return nil
		}
		for i, p := range r.pads {
			used := isUsedNet(p.Net)
			switch g := r.pins[i]; {
			case g == pinGND && used && !IsGround(p.Net), g >= 0 && IsGround(p.Net),
				g == pin3V3 && used && !isNetVolt(p.Net, 3.3):
				return nil
			case g >= 0:
				out[g] = p
			}
		}
	}
	return out
}

func numberedPads(f *kicad.Footprint) []*kicad.Pad {
	if f == nil {
		return nil
	}
	var ps []*kicad.Pad
	for _, p := range f.Pads {
		if _, ok := atoiSafe(p.Number); ok {
			ps = append(ps, p)
		}
	}
	sort.SliceStable(ps, func(i, j int) bool { return natLess(ps[i].Number, ps[j].Number) })
	return ps
}

// orient returns the row starting at its supply pin.
func orient(ps []*kicad.Pad, reverse bool) []*kicad.Pad {
	out := append([]*kicad.Pad{}, ps...)
	if reverse {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

// sameEnd orients ps to start at the same end of the module as ref.
func sameEnd(ps, ref []*kicad.Pad) []*kicad.Pad {
	if len(ps) == 0 || len(ref) == 0 {
		return ps
	}
	dist := func(p *kicad.Pad) float64 { d := p.At.Sub(ref[0].At); return d.Dot(d) }
	return orient(ps, dist(ps[len(ps)-1]) < dist(ps[0]))
}

func isUsedNet(n string) bool { return n != "" && !strings.HasPrefix(n, "unconnected-") }

// transistorOn returns the transistor whose gate or base (pad 1 or G/B) is on net, directly or
// through one series resistor.
func transistorOn(b *kicad.Board, net string) *kicad.Footprint {
	nets := []string{net}
	for _, f := range b.Footprints {
		if bom.Prefix(f.Ref) != "R" || len(f.Pads) != 2 {
			continue
		}
		for i, p := range f.Pads {
			far := f.Pads[1-i].Net
			if _, rail := NetVoltage(far); p.Net == net && isUsedNet(far) && far != net && !rail && !IsGround(far) {
				nets = append(nets, far)
			}
		}
	}
	for _, n := range nets {
		for _, f := range b.Footprints {
			if bom.Prefix(f.Ref) != "Q" {
				continue
			}
			for _, p := range f.Pads {
				if p.Net == n && isGate(p) {
					return f
				}
			}
		}
	}
	return nil
}

// switchedLoads lists the scenario loads (by index) whose current flows through a transistor: a
// load set on the transistor itself, or on parts connected to the net it switches. A part with
// its own ground pin does not return its current through the transistor.
func switchedLoads(b *kicad.Board, sc Scenario, q *kicad.Footprint) []int {
	parts := map[string]bool{}
	for _, p := range q.Pads {
		if _, rail := NetVoltage(p.Net); !isUsedNet(p.Net) || isGate(p) || rail || IsGround(p.Net) {
			continue
		}
		for _, o := range b.Pads() {
			if o.Net == p.Net && o.Ref != q.Ref {
				if f := b.FootprintByRef(o.Ref); f != nil && !hasGround(f) {
					parts[o.Ref] = true
				}
			}
		}
	}
	var out []int
	for i, l := range sc.Loads {
		if l.Ref == q.Ref || parts[l.Ref] {
			out = append(out, i)
		}
	}
	return out
}

func isGate(p *kicad.Pad) bool { return p.Number == "1" || p.Number == "G" || p.Number == "B" }

// switchedCurrent is the scenario current through a transistor when it is fully on.
func switchedCurrent(b *kicad.Board, sc Scenario, q *kicad.Footprint) float64 {
	var onQ, onParts float64
	for _, i := range switchedLoads(b, sc, q) {
		if l := sc.Loads[i]; l.Ref == q.Ref {
			onQ += l.CurrentA
		} else {
			onParts += l.CurrentA
		}
	}
	return max(onQ, onParts) // the same current may be listed on both
}

func checkFirmware(rep *Report, b *kicad.Board, fw *fwsim.Result) {
	out := &FirmwareResult{Result: fw, Outputs: []FwOutput{}}
	rep.Firmware = out
	secs := fm(fw.Seconds, 0)
	add := func(code, sev string, pad *kicad.Pad, key string, a Args) {
		f := newFinding(code+"."+key, code, "firmware", sev, a)
		if pad != nil {
			x, y := pad.At.X, pad.At.Y
			f.X, f.Y = &x, &y
			f.Refs = []string{pad.Ref}
		}
		rep.Findings = append(rep.Findings, f)
	}
	pm := firmwarePins(b, rep.Scenario.Modules, fw)
	pads := pm.pads
	out.PinMap = pm.source
	st := pm.mcu == fwsim.STM32
	switch {
	case st && fw.Simulated:
		rep.addNote("note.fw.stm32", Args{"file": fw.File, "s": fm(fw.Seconds, 1), "chip": fw.Chip})
	case st && fw.Chip != "":
		rep.addNote("note.fw.unsupported", Args{"file": fw.File, "chip": fw.Chip})
	case st: // reported below
	case fw.Simulated:
		rep.addNote("note.fw", Args{"file": fw.File, "s": secs})
	default:
		rep.addNote("note.fw.nosim", Args{"file": fw.File})
	}
	if _, chip := stm32On(b); st && chip.Name == "" {
		add("fw.wrong_mcu", SevWarning, nil, "mcu", Args{"file": fw.File, "built": "STM32"})
	} else if !st && pads == nil && chip.Name != "" {
		add("fw.wrong_mcu", SevWarning, nil, "mcu", Args{"file": fw.File, "built": "ESP32"})
	} else if pads == nil {
		rep.addNote(map[bool]string{false: "note.fw.nomap", true: "note.fw.nomap.stm32"}[st], Args{"chip": chip.Name})
	}
	if fw.Crash != "" {
		add("fw.crash", SevError, nil, "boot", Args{"line": fw.Crash})
	} else if fw.Reset {
		add("fw.reset", SevWarning, nil, "boot", Args{"s": fm(fw.Seconds, 1)})
	} else if st && fw.Simulated && !fw.Started {
		add("fw.wrong_family", SevError, nil, "boot", Args{"chip": fw.Chip})
	} else if fw.Simulated && !fw.Started {
		add("fw.notstarted", SevWarning, nil, "boot", Args{"s": secs})
	}

	code := func(c string) string { // the ESP32 texts say "GPIO25", the STM32 ones "PB3"
		if st {
			return c + ".stm32"
		}
		return c
	}
	used := map[int]fwsim.PinUse{}
	for _, u := range fw.Pins {
		used[u.GPIO] = u
	}
	for g := 0; g < pm.count(); g++ {
		u, driven := used[g]
		pad := pads[g]
		gs := fmt.Sprint(g)
		if st {
			gs = pm.name(g)
		}
		var q *kicad.Footprint
		connected := pad != nil && isUsedNet(pad.Net)
		if connected {
			q = transistorOn(b, pad.Net)
		}
		if !driven && q == nil && !(connected && (pm.flash(g) || pm.console(g))) {
			continue
		}
		o := FwOutput{PinUse: u, Name: pm.name(g)}
		o.GPIO = g
		if pad != nil {
			o.Pin = pad.ID()
		}
		if connected {
			o.Net = pad.Net
		}
		if q != nil {
			o.Drives, o.LoadA = q.Ref, switchedCurrent(b, rep.Scenario, q)
		}
		if driven || q != nil {
			out.Outputs = append(out.Outputs, o)
		}

		inputOnly := pm.inputOnly(g)
		if connected {
			a := Args{"net": pad.Net, "gpio": gs, "pin": pad.ID()}
			switch {
			case pm.flash(g):
				add("fw.flash_pin", SevError, pad, gs, a)
			case pm.console(g) && !uartRe.MatchString(pad.Net):
				add("fw.console_pin", SevWarning, pad, gs, a)
			case inputOnly && q != nil:
				a["ref"] = q.Ref
				add("fw.input_only", SevError, pad, gs, a)
			}
		}
		if driven && inputOnly {
			add("fw.drives_input", SevError, pad, gs, Args{"gpio": gs})
			continue
		}
		if driven && pm.debug(g) {
			add("fw.swd_pin", SevWarning, pad, gs, Args{"gpio": gs})
		}
		if driven && pad != nil && !connected && !pm.spare(g) {
			add(code("fw.unconnected"), SevWarning, pad, gs, Args{"gpio": gs, "pin": pad.ID(), "mode": strings.ToUpper(u.Mode)})
		}
		if q == nil || inputOnly || !fw.Simulated {
			continue
		}
		if u.PeakPct == 0 {
			if !fw.Started || fw.Crash != "" {
				continue // it never got to the point of driving the pin
			}
			add(code("fw.undriven"), SevWarning, pad, gs, Args{"gpio": gs, "net": pad.Net, "ref": q.Ref, "s": secs})
		} else if o.LoadA == 0 {
			add(code("fw.noload"), SevWarning, pad, gs, Args{"gpio": gs, "ref": q.Ref, "duty": fm(u.PeakPct, 0)})
		}
	}
}
