// Package analysis runs every board check and simulation and builds the report.
package analysis

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/kicad"
	"boardcheck/internal/stm32sim"
)

// Scenario is the operating point the board is simulated at. Anything the
// user does not specify is inferred and marked Assumed so the report can say so.
type Scenario struct {
	AmbientC    float64       `json:"ambientC"`
	AirflowMS   float64       `json:"airflowMs"`  // 0 = natural convection
	PlatingUm   float64       `json:"platingUm"`  // via barrel plating thickness
	FabProfile  string        `json:"fabProfile"` // key into FabProfiles
	Rails       []Rail        `json:"rails"`
	Loads       []Load        `json:"loads"`
	Regulators  []Regulator   `json:"regulators"`
	Parts       []PartThermal `json:"parts"` // per-part dissipation / limits overrides
	Modules     []Module      `json:"modules,omitempty"`
	Assumed     []string      `json:"assumed,omitempty"`
	AssumedMsgs []Msg         `json:"assumedMsgs,omitempty"`
}

// Rail is a supply (or return) net fed at Source pads.
type Rail struct {
	Net         string   `json:"net"`
	Voltage     float64  `json:"voltage"`
	Source      []string `json:"source"` // "J1" (all pads of J1 on the net) or "J1.A4"
	MaxDropPct  float64  `json:"maxDropPct"`
	MaxCurrentA float64  `json:"maxCurrentA,omitempty"` // source capability, 0 = unknown
	Assumed     bool     `json:"assumed,omitempty"`
}

// Load draws CurrentA from Net and returns it through ReturnNet at the part's pads.
// Net may be empty for a return-only injection, e.g. a low-side MOSFET that
// sinks a motor's current into GND.
type Load struct {
	Ref       string  `json:"ref"`
	Net       string  `json:"net"`
	ReturnNet string  `json:"returnNet"`
	CurrentA  float64 `json:"currentA"`
	Assumed   bool    `json:"assumed,omitempty"`
}

// Regulator converts InNet to OutNet. Linear regulators dissipate (Vin-Vout)*Iout;
// switchers dissipate Pout*(1/eff-1) and draw Pin/Vin from the input.
type Regulator struct {
	Ref        string  `json:"ref"`
	InNet      string  `json:"inNet"`
	OutNet     string  `json:"outNet"`
	ReturnNet  string  `json:"returnNet"`
	Type       string  `json:"type"` // linear | switching | switch (load switch / MOSFET pass element)
	RonOhm     float64 `json:"ronOhm,omitempty"`
	DropV      float64 `json:"dropV,omitempty"` // fixed drop of a series diode (type switch)
	Efficiency float64 `json:"efficiency,omitempty"`
	QuiescentA float64 `json:"quiescentA,omitempty"`
}

// PartThermal overrides power and temperature limits for one part.
type PartThermal struct {
	Ref      string   `json:"ref"`
	PowerW   *float64 `json:"powerW,omitempty"`
	MaxTempC float64  `json:"maxTempC,omitempty"`
	ThetaJB  float64  `json:"thetaJB,omitempty"` // junction-to-board °C/W
}

var voltRe = regexp.MustCompile(`(?i)^[+]?(\d+)(?:[V.](\d+))?V?(?:\d+)?$`)

// NetVoltage guesses a supply voltage from a net name: +5V, 3V3, +3.3V, VCC_12V, VBUS.
func NetVoltage(net string) (float64, bool) {
	n := strings.ToUpper(strings.TrimPrefix(net, "/"))
	if IsGround(n) {
		return 0, true
	}
	for _, tok := range regexp.MustCompile(`[_\-\s()]+`).Split(n, -1) {
		tok = strings.TrimPrefix(tok, "+")
		if !strings.ContainsAny(tok, "V") || len(tok) > 6 {
			continue
		}
		// 3V3, 5V, 12V, 3.3V, 1V8, and with a domain suffix: 5VD, 3V3A
		if m := regexp.MustCompile(`^(\d+)V(\d+)[A-Z]{0,2}$`).FindStringSubmatch(tok); m != nil {
			v, _ := strconv.ParseFloat(m[1]+"."+m[2], 64)
			return v, true
		}
		if m := regexp.MustCompile(`^(\d+(?:\.\d+)?)V[A-Z]{0,2}$`).FindStringSubmatch(tok); m != nil {
			v, _ := strconv.ParseFloat(m[1], 64)
			return v, true
		}
	}
	switch {
	case strings.Contains(n, "VBUS") || strings.Contains(n, "USB"):
		return 5, true
	case n == "VCC" || n == "VDD" || n == "+VCC":
		return 3.3, true
	}
	return 0, false
}

// IsGround reports whether a net name is a ground/return net.
func IsGround(net string) bool {
	n := strings.ToUpper(strings.TrimPrefix(net, "/"))
	return n == "GND" || n == "GNDA" || n == "GNDD" || n == "AGND" || n == "DGND" || n == "PGND" || n == "VSS" || n == "0V" || strings.HasPrefix(n, "GND_") || n == "EARTH"
}

// IsPowerNet reports whether a net looks like a supply rail.
func IsPowerNet(net string) bool {
	if IsGround(net) {
		return true
	}
	n := strings.ToUpper(strings.TrimPrefix(net, "/"))
	if strings.HasPrefix(n, "NET-(") {
		return false
	}
	if _, ok := NetVoltage(net); ok && (strings.HasPrefix(n, "+") || strings.Contains(n, "V") && len(n) <= 10 || strings.HasPrefix(n, "V")) {
		return true
	}
	return isBatteryNet(n)
}

var batteryNetRe = regexp.MustCompile(`^\+?(V?BATT?|VBAT(_IN|_F)?|VIN|V_IN|VCC_IN|VSYS|PWR_IN|DC_IN|VMAIN)$`)

func isBatteryNet(upper string) bool { return batteryNetRe.MatchString(upper) }

var rangeVoltRe = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*(?:-|–|~|\.\.|to)\s*(\d+(?:\.\d+)?)\s*V`)
var singleVoltRe = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*V\b`)

// connectorVoltage reads a supply voltage from a connector value like "BATT_IN 8-18V" or "12V DC".
// For a range it picks 12 V when inside the range (a common lead-acid / 3S nominal), else the midpoint.
func connectorVoltage(value string) (float64, bool) {
	if m := rangeVoltRe.FindStringSubmatch(value); m != nil {
		lo, _ := strconv.ParseFloat(m[1], 64)
		hi, _ := strconv.ParseFloat(m[2], 64)
		if lo <= 12 && hi >= 12 {
			return 12, true
		}
		return (lo + hi) / 2, true
	}
	if m := singleVoltRe.FindStringSubmatch(value); m != nil {
		v, _ := strconv.ParseFloat(m[1], 64)
		return v, v > 0
	}
	return 0, false
}

var powerConnRe = regexp.MustCompile(`(?i)(BATT|BAT_|PWR|POWER|VIN|DC.?IN|DC.?JACK|BARREL|SUPPLY|USB|INPUT|_IN\b|\bIN\b|CHARGE)`)
var moduleRe = regexp.MustCompile(`(?i)(ESP32|ESP8266|DEVKIT|ARDUINO|NANO|PICO|STM32|MODULE|WROOM|WEMOS|NODEMCU)`)
var regulatorRe = regexp.MustCompile(`(?i)(LDO|AMS1117|LM1117|REG|LM78|78[0-9]{2}|79[0-9]{2}|LM2596|LM2576|LM2678|XL40|XL60|XL7|MP1584|MP2307|MP2315|AP2[12][0-9]{2}|AP73[0-9]{2}|ME6211|RT9013|HT73|XC6206|MIC5[0-9]{3}|NCP1117|SPX3819|TPS5|TPS6|TPS7|TLV7|MCP1700|MCP1702|LP2985|BUCK|BOOST|DC-DC|DCDC|MINI360|SY8)`)

var clampDiodeRe = regexp.MustCompile(`(?i)(ZENER|BZT|BZX|MMSZ|SMAJ|SMBJ|SMCJ|P6KE|1\.5KE|TVS|ESD|PESD)`)

// sensorRe matches low-power sensors, which draw a few mA at most.
var sensorRe = regexp.MustCompile(`\b(ENS[12][0-9]{2}|BM[EPIA][0-9]{3}|SHT[0-9]|AHT[0-9]|HDC[0-9]{4}|HTU[0-9]|SI70[0-9]{2}|MPU-?[0-9]{4}|ICM-?[0-9]{5}|LSM[0-9]|LIS[0-9]|QMC[0-9]{4}|HMC[0-9]{4}|INA[0-9]{3}|TMP[0-9]{3}|LM75|DS18B20|VEML[0-9]{4}|BH1750|SGP[0-9]{2}|MAX31[0-9]{3})`)

// seriesRank orders candidate pass elements: fuse and reverse-polarity FET first.
func seriesRank(f *kicad.Footprint) int {
	return map[string]int{"F": 0, "Q": 1, "JP": 2, "SW": 3, "FB": 4, "L": 5, "R": 6, "D": 7}[bom.Prefix(f.Ref)]
}

func isRegulator(f *kicad.Footprint) bool { return regulatorRe.MatchString(f.Value + " " + f.Lib) }

// seriesParts can sit in a supply path between a connector and a rail (fuse, reverse-polarity FET/diode, ferrite, jumper, shunt).
func isSeriesPart(f *kicad.Footprint) bool {
	switch bom.Prefix(f.Ref) {
	case "D":
		// rectifier/Schottky in series is possible; Zener/TVS clamps are not in the supply path
		return !clampDiodeRe.MatchString(f.Value + " " + f.Lib)
	case "F", "FB", "Q", "JP", "SW", "L":
		return true
	case "R":
		v := bom.ParseValue("R", f.Value)
		return v.Base > 0 && v.Base < 0.5
	}
	return false
}

// defaultLoadA is the current assumed for a part on a rail when the user gave none.
func defaultLoadA(f *kicad.Footprint) float64 {
	switch bom.Prefix(f.Ref) {
	case "U", "IC":
		if isRegulator(f) {
			return 0.005 // regulator whose output could not be traced: only its quiescent current
		}
		v := strings.ToUpper(f.Value + " " + f.Lib)
		switch {
		case strings.Contains(v, "ESP32-H2") || strings.Contains(v, "ESP32H2"):
			return 0.14 // 802.15.4/BLE TX peaks, no Wi-Fi
		case strings.Contains(v, "ESP32") || strings.Contains(v, "ESP-") || strings.Contains(v, "WROOM"):
			return 0.35 // Wi-Fi TX peaks
		case strings.Contains(v, "BTS79") || strings.Contains(v, "DRV") || strings.Contains(v, "L298") || strings.Contains(v, "MOTOR"):
			return 2
		case strings.Contains(v, "555"):
			return 0.01
		case sensorRe.MatchString(v):
			return 0.005
		}
		return 0.05
	case "D", "LED":
		if strings.Contains(strings.ToUpper(f.Lib+f.Value), "LED") {
			return 0.01
		}
		return 0
	case "M", "MOT":
		return 1
	case "BZ", "LS":
		return 0.03
	case "J", "P", "CN", "U_MOD":
		if _, ok := stm32sim.FindChip(f.Value + " " + f.Lib); ok {
			return 0.1 // STM32 board: no radio
		}
		if moduleRe.MatchString(f.Value + " " + f.Lib) {
			return 0.35 // dev board plugged into headers (ESP32 Wi-Fi peaks)
		}
		return 0
	}
	return 0
}

func (sc *Scenario) assume(code string, a Args) {
	sc.Assumed = append(sc.Assumed, msgText(code, a))
	sc.AssumedMsgs = append(sc.AssumedMsgs, Msg{Code: code, Args: a})
}

// AutoComplete fills in what the user left blank: rails from net names,
// sources at connectors, and loads at ICs. Every inference is listed in Assumed.
func AutoComplete(sc Scenario, b *kicad.Board) Scenario {
	if sc.AmbientC == 0 {
		sc.AmbientC = 25
	}
	if sc.PlatingUm == 0 {
		sc.PlatingUm = 20
	}
	if sc.FabProfile == "" {
		sc.FabProfile = "jlcpcb-standard"
	}
	padsOnNet := map[string][]*kicad.Pad{}
	for _, p := range b.Pads() {
		if p.Net != "" {
			padsOnNet[p.Net] = append(padsOnNet[p.Net], p)
		}
	}
	have := map[string]bool{}
	for _, r := range sc.Rails {
		have[r.Net] = true
	}
	var gnd string
	for _, n := range b.Nets {
		if IsGround(n) {
			if gnd == "" || len(padsOnNet[n]) > len(padsOnNet[gnd]) {
				gnd = n
			}
		}
	}
	if len(sc.Regulators) == 0 {
		sc.Regulators = inferRegulators(b, gnd)
		for _, r := range sc.Regulators {
			sc.assume("assumed.reg", Args{"ref": r.Ref, "in": r.InNet, "out": r.OutNet, "type": r.Type})
		}
	}
	// Plug-in dev boards (pairs of headers): one load on VIN, and their 3V3 pin is a
	// limited supply from the module's own LDO.
	modRef := map[string]bool{}
	if sc.Modules == nil {
		sc.Modules = DetectModules(b)
		for _, m := range sc.Modules {
			sc.assume("assumed.module", Args{"name": m.Name, "refs": strings.Join(m.Refs, "+")})
		}
	}
	for _, m := range sc.Modules {
		for _, r := range m.Refs {
			modRef[r] = true
		}
		if m.V3Net != "" && !have[m.V3Net] && m.Kind == "esp32-devkit" {
			sc.Rails = append(sc.Rails, Rail{Net: m.V3Net, Voltage: 3.3, Source: []string{m.V3Pin}, MaxDropPct: 5, MaxCurrentA: devkit3V3Budget, Assumed: true})
			have[m.V3Net] = true
			sc.assume("assumed.rail3v3", Args{"net": m.V3Net, "pin": m.V3Pin, "max": fm(devkit3V3Budget*1000, 0)})
		}
	}
	// Supply rails
	for _, n := range b.Nets {
		if have[n] || !IsPowerNet(n) || len(padsOnNet[n]) < 2 || strings.HasPrefix(n, "unconnected-") {
			continue
		}
		src, conn := guessSource(padsOnNet[n], b, sc.Regulators, n)
		if len(src) == 0 {
			continue
		}
		v, ok := NetVoltage(n)
		if !ok || (v == 0 && !IsGround(n)) {
			if conn == nil {
				continue
			}
			if v, ok = connectorVoltage(conn.Value); !ok {
				continue
			}
		}
		if IsGround(n) {
			if c := mainInputConnector(b, padsOnNet); c != nil {
				src = []string{c.Ref}
			}
		}
		sc.Rails = append(sc.Rails, Rail{Net: n, Voltage: v, Source: src, MaxDropPct: 5, Assumed: true})
		have[n] = true
		sc.assume("assumed.rail", Args{"net": n, "v": strconv.FormatFloat(v, 'g', 3, 64), "src": strings.Join(src, ",")})
	}
	for i := range sc.Rails {
		if sc.Rails[i].MaxDropPct == 0 {
			sc.Rails[i].MaxDropPct = 5
		}
	}
	sc.inferPassElements(b, padsOnNet)
	// Loads
	userLoads := len(sc.Loads) > 0
	if !userLoads {
		isSource := map[string]bool{}
		for _, r := range sc.Rails {
			for _, s := range r.Source {
				isSource[strings.SplitN(s, ".", 2)[0]] = true
			}
		}
		for _, r := range sc.Rails {
			if IsGround(r.Net) {
				continue
			}
			for _, f := range b.Footprints {
				if isSource[f.Ref] || f.DNP || modRef[f.Ref] {
					continue
				}
				onRail, onRet := false, ""
				for _, p := range f.Pads {
					if p.Net == r.Net {
						onRail = true
					}
					if IsGround(p.Net) {
						onRet = p.Net
					}
				}
				if !onRail {
					continue
				}
				a := defaultLoadA(f)
				if a == 0 {
					continue
				}
				if onRet == "" {
					onRet = gnd
				}
				sc.Loads = append(sc.Loads, Load{Ref: f.Ref, Net: r.Net, ReturnNet: onRet, CurrentA: a, Assumed: true})
				sc.assume("assumed.load", Args{"ref": f.Ref, "ma": strconv.FormatFloat(a*1000, 'g', 4, 64), "net": r.Net})
			}
		}
	}
	if !userLoads {
		for _, m := range sc.Modules {
			if m.VinNet == "" || !have[m.VinNet] {
				continue
			}
			ref := strings.SplitN(m.VinPin, ".", 2)[0]
			sc.Loads = append(sc.Loads, Load{Ref: ref, Net: m.VinNet, ReturnNet: m.GndNet, CurrentA: devkitDrawA, Assumed: true})
			sc.assume("assumed.load", Args{"ref": m.Name + " (" + ref + ")", "ma": fm(devkitDrawA*1000, 0), "net": m.VinNet})
		}
	}
	for i := range sc.Loads {
		if sc.Loads[i].ReturnNet == "" {
			sc.Loads[i].ReturnNet = gnd
		}
	}
	sort.SliceStable(sc.Rails, func(i, j int) bool { return sc.Rails[i].Net < sc.Rails[j].Net })
	return sc
}

// guessSource picks where a rail enters the board and, when it traces back to a
// connector, returns that connector (so its value can supply the voltage).
// Order: a regulator whose output is the net; a pass element (fuse, reverse-polarity
// FET, diode…) that leads back to a power-input connector; a power-input connector
// directly on the net; a plugged-in module (dev-board 3V3/5V pins).
func guessSource(pads []*kicad.Pad, b *kicad.Board, regs []Regulator, net string) ([]string, *kicad.Footprint) {
	for _, r := range regs {
		if r.OutNet == net {
			return []string{r.Ref}, nil
		}
	}
	refs := map[string]bool{}
	for _, p := range pads {
		refs[p.Ref] = true
	}
	var sorted []string
	for r := range refs {
		sorted = append(sorted, r)
	}
	sort.Strings(sorted)
	// power-input connector on the net
	for _, r := range sorted {
		f := b.FootprintByRef(r)
		if f != nil && isPowerConnector(f) {
			return []string{r}, f
		}
	}
	// pass element leading to a power-input connector
	bySeries := append([]string(nil), sorted...)
	sort.SliceStable(bySeries, func(i, j int) bool {
		fi, fj := b.FootprintByRef(bySeries[i]), b.FootprintByRef(bySeries[j])
		return fi != nil && fj != nil && seriesRank(fi) < seriesRank(fj)
	})
	for _, r := range bySeries {
		f := b.FootprintByRef(r)
		if f == nil || !isSeriesPart(f) {
			continue
		}
		if c := traceToConnector(b, f, net, 4); c != nil {
			return []string{r}, c
		}
	}
	// dev-board/module pins (e.g. the 3V3 pin of an ESP32 DevKit)
	if !IsGround(net) {
		for _, r := range sorted {
			f := b.FootprintByRef(r)
			if f != nil && isConnector(f) && moduleRe.MatchString(f.Value+" "+f.Lib) {
				if _, ok := NetVoltage(net); ok {
					return []string{r}, nil
				}
			}
		}
	}
	// any 2-pin connector carrying the net and ground
	for _, r := range sorted {
		f := b.FootprintByRef(r)
		if f != nil && isConnector(f) && len(f.Pads) <= 3 && hasGround(f) {
			return []string{r}, f
		}
	}
	return nil, nil
}

func isConnector(f *kicad.Footprint) bool {
	switch bom.Prefix(f.Ref) {
	case "J", "P", "CN", "X", "BT", "TB":
		return true
	}
	return false
}

func isPowerConnector(f *kicad.Footprint) bool {
	if !isConnector(f) || moduleRe.MatchString(f.Value) {
		return false
	}
	if bom.Prefix(f.Ref) == "BT" || powerConnRe.MatchString(f.Value) {
		return true
	}
	lib := strings.ToUpper(f.Lib)
	return strings.Contains(lib, "BARREL") || strings.Contains(lib, "DCJACK") || strings.Contains(lib, "BATTERY")
}

func hasGround(f *kicad.Footprint) bool {
	for _, p := range f.Pads {
		if IsGround(p.Net) {
			return true
		}
	}
	return false
}

// traceToConnector walks through series parts from f (entered on net) to find a power-input connector.
func traceToConnector(b *kicad.Board, f *kicad.Footprint, from string, depth int) *kicad.Footprint {
	if depth == 0 {
		return nil
	}
	for _, p := range f.Pads {
		n := p.Net
		if n == "" || n == from || IsGround(n) || strings.HasPrefix(n, "unconnected-") {
			continue
		}
		for _, g := range b.Footprints {
			if g == f {
				continue
			}
			on := false
			for _, q := range g.Pads {
				if q.Net == n {
					on = true
					break
				}
			}
			if !on {
				continue
			}
			if isPowerConnector(g) {
				return g
			}
			if isSeriesPart(g) {
				if c := traceToConnector(b, g, n, depth-1); c != nil {
					return c
				}
			}
		}
	}
	return nil
}

// mainInputConnector is the power-input connector that carries ground: the battery/DC jack.
func mainInputConnector(b *kicad.Board, padsOnNet map[string][]*kicad.Pad) *kicad.Footprint {
	var best *kicad.Footprint
	for _, f := range b.Footprints {
		if isPowerConnector(f) && hasGround(f) {
			if best == nil || bom.Prefix(f.Ref) == "BT" {
				best = f
			}
		}
	}
	return best
}

// inferRegulators recognises regulators by part value and finds their in/out nets:
// input = the highest-voltage (or battery) power net on its pins, output = another power net with a known voltage.
func inferRegulators(b *kicad.Board, gnd string) []Regulator {
	var out []Regulator
	for _, f := range b.Footprints {
		if f.DNP || bom.Prefix(f.Ref) != "U" && bom.Prefix(f.Ref) != "PS" && bom.Prefix(f.Ref) != "VR" || !isRegulator(f) {
			continue
		}
		nets := map[string]bool{}
		for _, p := range f.Pads {
			if p.Net != "" && !IsGround(p.Net) && IsPowerNet(p.Net) {
				nets[p.Net] = true
			}
		}
		in, out2 := "", ""
		inV, outV := -1.0, -1.0
		for n := range nets {
			v, ok := NetVoltage(n)
			if !ok || isBatteryNet(strings.ToUpper(strings.TrimPrefix(n, "/"))) {
				v = 1e6 // battery/input nets are the highest
			}
			if v > inV {
				if in != "" && inV < 1e6 && inV > outV {
					out2, outV = in, inV
				}
				in, inV = n, v
			} else if v > outV {
				out2, outV = n, v
			}
		}
		if in == "" || out2 == "" {
			continue
		}
		typ := "switching"
		v := strings.ToUpper(f.Value + " " + f.Lib)
		if regexp.MustCompile(`LDO|1117|LM78|78[0-9]{2}|AP2[12][0-9]{2}|AP73[0-9]{2}|ME6211|RT9013|HT73|XC6206|MIC5[0-9]{3}|SPX3819|TPS7|MCP170|LP2985|TLV7`).MatchString(v) {
			typ = "linear"
		}
		out = append(out, Regulator{Ref: f.Ref, InNet: in, OutNet: out2, ReturnNet: gnd, Type: typ, Efficiency: map[bool]float64{true: 0.85, false: 0}[typ == "switching"]})
	}
	return out
}
