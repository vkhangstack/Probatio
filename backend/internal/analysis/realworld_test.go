package analysis

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"

	"boardcheck/internal/kicad"
)

// ---- a small board builder ----

// tpart is a footprint for a test. Pads are "net" or "net=pinfunction", in a row or in two rows.
type tpart struct {
	ref, value, lib string
	x, y            float64
	pads            []string
	rows            float64 // distance between two pad rows; 0 is a single row
	smd             bool
	note, extra     string
	court           [2]float64 // courtyard w×h around the pads' middle; 0 is none
	back, dnp       bool
}

func (p tpart) String() string {
	layer, kind, layers := "F.Cu", `thru_hole circle`, `"*.Cu"`
	if p.back {
		layer = "B.Cu"
	}
	size, drill, pitch := 1.7, "(drill 1)", 2.54
	if p.smd {
		kind, layers, size, drill, pitch = "smd rect", `"`+layer+`"`, 0.8, "", 1.6
	}
	var b strings.Builder
	fmt.Fprintf(&b, `(footprint "%s" (layer "%s") (at %g %g) (property "Reference" "%s") (property "Value" "%s")`, p.lib, layer, p.x, p.y, p.ref, p.value)
	if p.note != "" {
		fmt.Fprintf(&b, ` (property "Description" "%s")`, p.note)
	}
	if p.dnp {
		b.WriteString(` (attr smd dnp)`)
	}
	per := len(p.pads)
	if p.rows > 0 {
		per = (per + 1) / 2
	}
	for i, pad := range p.pads {
		net, fn, _ := strings.Cut(pad, "=")
		x, y := float64(i%per)*pitch, 0.0
		if i >= per {
			y = p.rows
		}
		fmt.Fprintf(&b, ` (pad "%d" %s (at %g %g) (size %g %g) %s (layers %s) (net "%s") (pinfunction "%s"))`, i+1, kind, x, y, size, size, drill, layers, net, fn)
	}
	if p.court[0] > 0 {
		cx, cy := float64(max(per, 1)-1)*pitch/2, p.rows/2
		fmt.Fprintf(&b, ` (fp_rect (start %g %g) (end %g %g) (layer "%s.CrtYd"))`, cx-p.court[0]/2, cy-p.court[1]/2, cx+p.court[0]/2, cy+p.court[1]/2, layer[:1])
	}
	b.WriteString(p.extra + ")\n")
	return b.String()
}

func boardSrc(parts ...tpart) string {
	var b strings.Builder
	b.WriteString(`(kicad_pcb (version 20240108) (generator "test") (general (thickness 1.6))
 (layers (0 "F.Cu" signal) (31 "B.Cu" signal) (44 "Edge.Cuts" user)) (gr_rect (start 0 0) (end 120 100) (layer "Edge.Cuts"))
`)
	for _, p := range parts {
		b.WriteString(p.String())
	}
	return b.String() + ")"
}

func parse(t *testing.T, parts ...tpart) *kicad.Board {
	t.Helper()
	b, err := kicad.ParseBoard(boardSrc(parts...))
	if err != nil {
		t.Fatal(err)
	}
	b.ResolvePadLayers()
	return b
}

func infer(t *testing.T, parts ...tpart) Scenario {
	t.Helper()
	return AutoComplete(Scenario{}, parse(t, parts...))
}

func source(sc Scenario, net string) string {
	for _, r := range sc.Rails {
		if r.Net == net {
			return strings.Join(r.Source, ",")
		}
	}
	return ""
}

func load(sc Scenario, ref string) (string, float64) {
	for _, l := range sc.Loads {
		if l.Ref == ref {
			return l.Net, l.CurrentA
		}
	}
	return "", 0
}

func converter(sc Scenario, ref string) string {
	for _, r := range sc.Regulators {
		if r.Ref == ref {
			return r.InNet + ">" + r.OutNet + " " + r.Type
		}
	}
	return ""
}

func codes(fs []Finding, code string) []string {
	var out []string
	for _, f := range fs {
		if f.Code == code {
			out = append(out, strings.Join(f.Refs, "/"))
		}
	}
	sort.Strings(out)
	return out
}

// ---- names ----

func TestNetNamesInTheWild(t *testing.T) {
	none := math.NaN()
	for net, want := range map[string]float64{
		"+3V3": 3.3, "+3.3V": 3.3, "3V3_ESP": 3.3, "/3V3_SENSOR": 3.3, "VDD_3V3": 3.3, "VCC3V3": 3.3, "VCC_33": 3.3, "VDD33": 3.3, "+3.3VA": 3.3,
		"+1V8": 1.8, "VDD18": 1.8, "+5V": 5, "5V_USB": 5, "+5VD": 5, "VCC5V0": 5, "VCC5": 5, "V5": 5, "VBUS": 5, "/USB_5V": 5, "USB_VBUS": 5,
		"+12V": 12, "/12V_IN": 12, "12V_F": 12, "+24V": 24,
		"GND": 0, "AGND": 0, "PGND": 0, "GND1": 0, "GND2": 0, "GNDPWR": 0, "GND_ISO": 0, "VSS": 0,
		// signals named after a rail
		"5V_EN": none, "/3V3_PG": none, "12V_SENSE": none, "5V_FB": none, "VBUS_DET": none, "/12V_ADC": none, "3V3_PGOOD": none,
		"USB_DP": none, "USB_DM": none, "USB_D+": none, "/USB_D-": none, "USB_CC1": none, "USB_ID": none, "USB1_DP": none, "USB_DN": none, "USB_P": none,
		"-12V": none, "/-5V": none, "SDA": none, "GPIO5": none, "/RELAY1": none, "Net-(U1-VCC)": none, "": none,
	} {
		got, ok := NetVoltage(net)
		if ok == math.IsNaN(want) || ok && math.Abs(got-want) > 1e-9 {
			t.Errorf("NetVoltage(%q) = %v, %v; want %v", net, got, ok, want)
		}
	}
	for net, want := range map[string]bool{
		"+3V3": true, "VBAT": true, "VSYS": true, "VBUS": true, "GND": true, "5V_EN": false, "USB_DP": false, "/VBUS_DET": false, "-12V": false, "SWDIO": false, "/LED_5": false,
	} {
		if IsPowerNet(net) != want {
			t.Errorf("IsPowerNet(%q) = %v", net, !want)
		}
	}
}

func TestDefaultLoads(t *testing.T) {
	for _, c := range []struct {
		ref, value, lib string
		want            float64
	}{
		// MCU boards and radio modules
		{"U1", "ESP32-WROOM-32E", "RF_Module:ESP32-WROOM-32", 0.35},
		{"U1", "ESP32-S3 Super Mini", "x:SuperMini", 0.35},
		{"U1", "ESP32-H2-MINI-1", "RF_Module:ESP32-H2", 0.14},
		{"U1", "ESP-12F", "RF_Module:ESP-12E", 0.35},
		{"U1", "WeMos D1 mini", "Module:WEMOS_D1_mini_light", 0.35},
		{"A1", "Arduino_Nano_v3.x", "Module:Arduino_Nano", 0.05},
		{"A1", "Arduino Nano ESP32", "Module:Arduino_Nano", 0.35},
		{"U1", "Raspberry Pi Pico", "Module:RaspberryPi_Pico", 0.1},
		{"U1", "Raspberry Pi Pico W", "Module:RaspberryPi_Pico", 0.35},
		{"J1", "ESP32 DevKit", "Connector_PinSocket_2.54mm:PinSocket_1x19", 0.35},
		{"J1", "Arduino Nano", "Connector_PinSocket_2.54mm:PinSocket_1x15", 0.05},
		// connectors whose family name only looks like an MCU board
		{"J1", "Conn_01x04", "Connector_Molex:Molex_PicoBlade_53261-0471", 0},
		{"J1", "Conn_01x04", "Connector_Molex:Molex_Pico-Lock_504050-0491", 0},
		{"J1", "Conn_01x02", "Connector_Molex:Molex_Nano-Fit_105309-xx02", 0},
		// other modules on a connector
		{"J5", "pH MODULE 5V/PO/GND", "AquaTemp:TB_3", 0.02},
		{"J5", "RELAY MODULE", "x:y", 0.08},
		{"J5", "SIM800L", "x:y", 2},
		{"J5", "LoRa RA-02", "x:y", 0.12},
		{"J4", "TFT+TOUCH VCC/GND/CS", "x:y", 0.1},
		{"J4", "OLED 0.96 I2C", "x:y", 0.03},
		{"J4", "GPS NEO-6M", "x:y", 0.05},
		{"J9", "I2C EXPANSION SCL/SDA/3V3/GND", "x:y", 0},
		{"J8", "FAN 12V +/-", "x:y", 0},
		{"J2", "Probe1 VCC/DATA/GND", "x:y", 0},
		// ICs
		{"U3", "ADS1115IDGS", "Package_SO:TSSOP-10", 0.0003}, // datasheet
		{"U3", "ADS1115", "Package_DFN_QFN:Texas_X2QFN-10", 0.005},
		{"U3", "PCF8574T", "Package_SO:SOIC-16", 0.005},
		{"U3", "DS3231M", "Package_SO:SOIC-16", 0.005},
		{"U3", "AT24C256", "Package_SO:SOIC-8", 0.005},
		{"U3", "LM358", "Package_SO:SOIC-8", 0.002}, // datasheet
		{"U3", "LM358B", "Package_SO:SOIC-8", 0.005},
		{"U3", "74HC595", "Package_SO:SOIC-16", 0.005},
		{"U3", "BME280", "x:y", 0.000714},                    // datasheet
		{"U3", "BTS7960B", "Package_TO_SOT_SMD:TO-263-7", 2}, // "7960" is not a 79xx regulator
		{"U3", "DRV8833", "Package_SO:HTSSOP-16", 2},
		{"U3", "SOMETHING", "x:y", 0.05},
		{"BZ1", "5V active", "Buzzer_Beeper:Buzzer_12x9.5RM7.6", 0.03},
		{"D1", "Green", "LED_SMD:LED_0805", 0.01},
		{"D2", "SS34", "Diode_SMD:D_SMA", 0},
		{"R1", "10k", "x:y", 0}, {"C1", "100nF", "x:y", 0}, {"H1", "M3", "x:y", 0},
	} {
		if got := defaultLoadA(&kicad.Footprint{Ref: c.ref, Value: c.value, Lib: c.lib}); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s %q (%s): %g A, want %g", c.ref, c.value, c.lib, got, c.want)
		}
	}
}

func TestRegulatorNames(t *testing.T) {
	for v, want := range map[string]bool{
		"AMS1117-3.3": true, "LM7805": true, "L7805CV": true, "78L05": true, "L78M12": true, "LM7912": true, "K7805-1000R3": true, "R-78E5.0-1.0": true,
		"AP2112K-3.3": true, "ME6211C33": true, "MP1584EN": true, "LM2596S-5.0": true, "LD1117S33": true, "TPS54331": true, "MINI360": true, "LMR33630ADDA": true, "AP62200WU": true, "LM1085-3.3": true, "LM2937IMP-5.0": true, "MCP1825S": true, "LM2575S-5.0": true,
		"BTS7960B": false, "ADS1115": false, "MAX7219": false, "74HC595": false, "ESP32-S3": false, "TP4056": false, "ATMEGA328P": false, "CD4078": false,
	} {
		if got := isRegulator(&kicad.Footprint{Ref: "U1", Value: v}); got != want {
			t.Errorf("isRegulator(%s) = %v", v, got)
		}
	}
	for v, want := range map[string]string{"L7805": "linear", "AMS1117-5.0": "linear", "K7805-1000R3": "switching", "R-78E5.0-1.0": "switching", "LM2596S-5.0": "switching"} {
		sc := infer(t, tpart{ref: "U1", value: v, pads: []string{"+12V", "GND", "+5V"}, x: 20, y: 20}, tpart{ref: "J1", value: "12V DC IN", pads: []string{"+12V", "GND"}, x: 40, y: 20})
		if got := converter(sc, "U1"); got != "+12V>+5V "+want {
			t.Errorf("%s: %q", v, got)
		}
	}
}

func TestPowerConnectors(t *testing.T) {
	for v, want := range map[string]bool{
		"12V DC IN +/-": true, "BATT_IN 8-18V": true, "USB_C_Receptacle": true, "PWR": true, "POWER INPUT 24V": true, "VIN": true, "MOTOR BATTERY": true,
		"FAN POWER": false, "LED PWR": false, "SENSOR INPUT": false, "PROBE IN": false, "AUDIO IN": false, "5V OUT": false, "POWER OUTPUT": false,
		"pH MODULE POWER": false, "ESP32 USB": false, "I2C": false,
	} {
		if got := isPowerConnector(&kicad.Footprint{Ref: "J1", Value: v}); got != want {
			t.Errorf("isPowerConnector(%q) = %v", v, got)
		}
	}
	if isPowerConnector(&kicad.Footprint{Ref: "U1", Value: "PWR"}) {
		t.Error("only connectors")
	}
}

// ---- how boards are powered ----

var (
	dcIn  = tpart{ref: "J1", value: "12V DC IN +/-", lib: "TB:TB_2", x: 5, y: 5, pads: []string{"+12V", "GND"}}
	buck  = tpart{ref: "U2", value: "R-78E5.0-1.0", lib: "Converter_DCDC:R-78E", x: 20, y: 5, pads: []string{"+12V", "GND", "+5V"}}
	ldo   = tpart{ref: "U4", value: "AMS1117-3.3", lib: "Package_TO_SOT_SMD:SOT-223", x: 40, y: 5, smd: true, pads: []string{"GND", "+3V3", "+5V"}}
	probe = tpart{ref: "J2", value: "Probe1 VCC/DATA/GND", lib: "TB:TB_3", x: 60, y: 5, pads: []string{"+3V3", "/OW1", "GND"}}
	adc   = tpart{ref: "U3", value: "ADS1115", lib: "Package_SO:TSSOP-10", x: 80, y: 5, smd: true, pads: []string{"+3V3", "GND", "/SDA", "/SCL"}}
)

// superMini is an 18-pin ESP32-S3 board on female headers; vin is the net of its 5V pin.
func superMini(vin, v3 string) tpart {
	return tpart{ref: "U1", value: "ESP32-S3 Super Mini", lib: "x:ESP32-S3_SuperMini", x: 20, y: 40, rows: 15.24, note: "2x female header 1x09, H=8.5mm (module plugs in, not soldered)",
		pads: []string{"/IO1", "/IO2", "/IO3", "/IO4", "/IO5", "/IO6", "/IO7", "/SDA", "/SCL", "/IO8", "/IO9", "/IO10", "/IO11", "/IO12", "/IO13", v3, "GND", vin}}
}

func diode(ref, k, a string) tpart {
	return tpart{ref: ref, value: "SS14", lib: "Diode_SMD:D_SOD-123", x: 50, y: 30, smd: true, pads: []string{k, a}}
}

// The user's board: 12 V → buck → 5 V → Schottky → dev board, whose own LDO makes 3V3 for the probes.
func TestDevBoardMakesTheRail(t *testing.T) {
	sc := infer(t, dcIn, buck, probe, adc, superMini("/VMOD", "+3V3"), diode("D11", "/VMOD", "+5V"))
	if s := source(sc, "+3V3"); s != "U1" {
		t.Errorf("+3V3 fed at %q, want the dev board, not the probe connector", s)
	}
	if s := source(sc, "/VMOD"); s != "D11" {
		t.Errorf("/VMOD fed at %q", s)
	}
	if c := converter(sc, "U1"); c != "/VMOD>+3V3 linear" {
		t.Errorf("U1: %q", c)
	}
	if c := converter(sc, "D11"); c != "+5V>/VMOD switch" {
		t.Errorf("D11: %q", c)
	}
	if n, a := load(sc, "U1"); n != "/VMOD" || a != wifiPeakA {
		t.Errorf("U1 draws %g A from %q", a, n)
	}
	if n, a := load(sc, "U3"); n != "+3V3" || a != 0.0003 {
		t.Errorf("U3 draws %g A from %q", a, n)
	}
	// 5 V × (350 + 0.3) mA through the R-78E at 35 % load (88.8 %)
	if got, want := newSupplyTree(sc).draw("+12V"), 5*0.3503/0.888/12; math.Abs(got-want) > 1e-4 {
		t.Errorf("12 V input %.4f A, want %.4f", got, want)
	}
}

func TestDevBoardSupplyVariants(t *testing.T) {
	soldered := func(p tpart) tpart { p.note = ""; return p }
	named := func(value string, p tpart) tpart { p.value, p.note = value, ""; return p }
	pinned := superMini("/MOD_IN=5V", "+3V3=3V3")
	usbIn := tpart{ref: "J7", value: "USB_C_Receptacle", x: 70, y: 40, pads: []string{"VBUS", "GND"}}
	fuse := tpart{ref: "F1", value: "500mA", lib: "Fuse:Fuse_1206", x: 50, y: 30, smd: true, pads: []string{"/MOD5", "+5V"}}
	for _, c := range []struct {
		name    string
		parts   []tpart
		v3src   string
		conv    string
		loadNet string
	}{
		{"5V pin straight on the rail", []tpart{dcIn, buck, probe, superMini("+5V", "+3V3")}, "U1", "+5V>+3V3 linear", "+5V"},
		{"through a fuse", []tpart{dcIn, buck, probe, superMini("/MOD5", "+3V3"), fuse}, "U1", "/MOD5>+3V3 linear", "/MOD5"},
		{"soldered board", []tpart{dcIn, buck, probe, soldered(superMini("+5V", "+3V3"))}, "U1", "+5V>+3V3 linear", "+5V"},
		{"Pico", []tpart{dcIn, buck, probe, named("Raspberry Pi Pico", superMini("+5V", "+3V3"))}, "U1", "+5V>+3V3 linear", "+5V"},
		{"from USB on the carrier", []tpart{usbIn, probe, superMini("VBUS", "+3V3")}, "U1", "VBUS>+3V3 linear", "VBUS"},
		{"unnamed net, named pin", []tpart{{ref: "J1", value: "5V DC IN", x: 5, y: 5, pads: []string{"/MOD_IN", "GND"}}, probe, pinned}, "U1", "/MOD_IN>+3V3 linear", "/MOD_IN"},
		{"only its own USB socket", []tpart{probe, adc, superMini("unconnected-(U1-5V-Pad18)", "+3V3")}, "U1", "", "+3V3"},
		{"LDO on the carrier feeds its 3V3 pin", []tpart{dcIn, buck, ldo, probe, superMini("unconnected-(U1-5V-Pad18)", "+3V3")}, "U4", "", "+3V3"},
		{"diode the wrong way round is no supply", []tpart{dcIn, buck, probe, adc, superMini("/VMOD", "+3V3"), diode("D11", "+5V", "/VMOD")}, "U1", "", "+3V3"},
	} {
		sc := infer(t, c.parts...)
		if s := source(sc, "+3V3"); s != c.v3src {
			t.Errorf("%s: +3V3 fed at %q, want %q", c.name, s, c.v3src)
		}
		if got := converter(sc, "U1"); got != c.conv {
			t.Errorf("%s: converter %q, want %q", c.name, got, c.conv)
		}
		if n, a := load(sc, "U1"); n != c.loadNet || a == 0 {
			t.Errorf("%s: U1 draws %g A from %q, want %q", c.name, a, n, c.loadNet)
		}
		seen := map[string]int{}
		for _, l := range sc.Loads {
			if seen[l.Ref]++; seen[l.Ref] > 1 {
				t.Errorf("%s: %s counted twice", c.name, l.Ref)
			}
		}
	}
}

// A bare module or chip has no regulator of its own, even with a 5 V sense pin.
func TestBareModuleIsOnlyALoad(t *testing.T) {
	for _, v := range []string{"ESP32-WROOM-32E", "ESP32-S3FN8", "STM32F103C8T6"} {
		u := tpart{ref: "U1", value: v, lib: "x:y", x: 40, y: 40, smd: true, pads: []string{"+3V3", "GND", "VBUS", "/IO1"}}
		sc := infer(t, dcIn, buck, ldo, probe, u)
		if c := converter(sc, "U1"); c != "" {
			t.Errorf("%s: regulator %q", v, c)
		}
		if n, _ := load(sc, "U1"); n != "+3V3" {
			t.Errorf("%s: load on %q", v, n)
		}
		if s := source(sc, "+3V3"); s != "U4" {
			t.Errorf("%s: +3V3 fed at %q", v, s)
		}
	}
}

func TestRailSources(t *testing.T) {
	psu := func(ref, value string, pads ...string) tpart {
		return tpart{ref: ref, value: value, lib: "TB:TB", x: 5, y: 40, pads: pads}
	}
	usb5 := tpart{ref: "U3", value: "ADS1115", x: 80, y: 30, smd: true, pads: []string{"+5V_USB", "GND"}}
	for _, c := range []struct {
		name  string
		parts []tpart
		net   string
		want  string
	}{
		{"probe with a data pin does not supply", []tpart{probe, adc}, "+3V3", ""},
		{"nor does an unnamed connector with a signal", []tpart{psu("J3", "Conn_01x03", "+3V3", "/DQ", "GND"), adc}, "+3V3", ""},
		{"plain two-pin connector does", []tpart{psu("J3", "Conn_01x02", "+3V3", "GND"), adc}, "+3V3", "J3"},
		{"two grounds and a supply", []tpart{psu("J3", "Conn_01x03", "+3V3", "GND", "GND"), adc}, "+3V3", "J3"},
		{"fan output does not", []tpart{psu("J3", "FAN 3V3", "+3V3", "GND"), adc}, "+3V3", ""},
		{"named inlet wins over a plain connector", []tpart{psu("J0", "Conn_01x02", "+12V", "GND"), dcIn}, "+12V", "J1"},
		{"module connector is not a source", []tpart{psu("J5", "pH MODULE 5V/PO/GND", "+5V", "/PO", "GND"), usb5, buck, dcIn}, "+5V", "U2"},
		{"branch behind a diode from the buck", []tpart{dcIn, buck, usb5, diode("D1", "+5V_USB", "+5V")}, "+5V_USB", "D1"},
		{"diode that blocks", []tpart{dcIn, buck, usb5, diode("D1", "+5V", "+5V_USB")}, "+5V_USB", ""},
	} {
		if got := source(infer(t, c.parts...), c.net); got != c.want {
			t.Errorf("%s: %s fed at %q, want %q", c.name, c.net, got, c.want)
		}
	}
	sc := infer(t, dcIn, buck, usb5, diode("D1", "+5V_USB", "+5V"))
	if c := converter(sc, "D1"); c != "+5V>+5V_USB switch" {
		t.Errorf("the branch must load the buck: %q", c)
	}
}

func TestDNPDrawsNothing(t *testing.T) {
	u := superMini("+5V", "+3V3")
	u.dnp = true
	sc := infer(t, dcIn, buck, probe, u)
	if _, a := load(sc, "U1"); a != 0 || converter(sc, "U1") != "" || source(sc, "+3V3") == "U1" {
		t.Errorf("unpopulated board used: %+v", sc)
	}
}

// What the scenario editor sends back unchanged must give the same operating point.
func TestScenarioRoundTrip(t *testing.T) {
	b := parse(t, dcIn, buck, probe, adc, superMini("/VMOD", "+3V3"), diode("D11", "/VMOD", "+5V"))
	first := AutoComplete(Scenario{}, b)
	sent := first
	sent.Assumed, sent.AssumedMsgs = nil, nil
	sent.Rails, sent.Loads = append([]Rail{}, first.Rails...), append([]Load{}, first.Loads...)
	for i := range sent.Rails {
		sent.Rails[i].Assumed = false
	}
	for i := range sent.Loads {
		sent.Loads[i].Assumed = false
	}
	again := AutoComplete(sent, b)
	if len(again.Rails) != len(first.Rails) || len(again.Loads) != len(first.Loads) || len(again.Regulators) != len(first.Regulators) {
		t.Fatalf("%d/%d/%d rails, loads, regulators became %d/%d/%d", len(first.Rails), len(first.Loads), len(first.Regulators), len(again.Rails), len(again.Loads), len(again.Regulators))
	}
	for _, l := range again.Loads {
		if !l.Assumed {
			t.Errorf("%s: an untouched guess became the user's", l.Ref)
		}
	}
}

// ---- heat ----

func TestIsSocketed(t *testing.T) {
	base := superMini("+5V", "+3V3")
	for _, c := range []struct {
		name string
		edit func(*tpart)
		want bool
	}{
		{"plugs in", func(p *tpart) {}, true},
		{"plugged into", func(p *tpart) { p.note = "Board plugged into 2x 1x9 headers" }, true},
		{"pin socket model", func(p *tpart) { p.note, p.extra = "", `(model "x/PinSocket_1x09_P2.54mm_Vertical.step")` }, true},
		{"pin header model", func(p *tpart) { p.note, p.extra = "", `(model "x/PinHeader_1x09_P2.54mm_Vertical.step")` }, false},
		{"nothing said", func(p *tpart) { p.note = "" }, false},
		{"not plugged in", func(p *tpart) { p.note = "Module is not plugged in, it is soldered directly" }, false},
		{"no socket", func(p *tpart) { p.note = "no pin socket, mounted flat" }, false},
		{"castellated", func(p *tpart) { p.note = "castellated; could also be plugged into female header" }, false},
		{"surface mount", func(p *tpart) { p.smd = true }, false},
		{"a connector", func(p *tpart) { p.ref = "J1" }, false},
		{"Arduino reference", func(p *tpart) { p.ref = "A1" }, true},
		{"three pins", func(p *tpart) { p.pads = p.pads[:3]; p.rows = 0 }, false},
	} {
		p := base
		c.edit(&p)
		if got := isSocketed(parse(t, p).Footprints[0]); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func runParts(t *testing.T, sc Scenario, parts ...tpart) *Report {
	t.Helper()
	rep, err := Run(Input{PCB: []byte(boardSrc(parts...)), Scenario: sc, MaxCells: 2500})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func thermalOf(t *testing.T, rep *Report, ref string) PartTemp {
	t.Helper()
	for _, p := range rep.Thermal.Parts {
		if p.Ref == ref {
			return p
		}
	}
	t.Fatalf("no temperature for %s", ref)
	return PartTemp{}
}

// Heat uses the average of an assumed Wi-Fi peak, but a current the user entered as it is.
func TestModuleHeat(t *testing.T) {
	mod := superMini("+5V", "+3V3")
	mod.court = [2]float64{24, 18.5}
	parts := []tpart{dcIn, buck, probe, adc, mod}
	rep := runParts(t, Scenario{}, parts...)
	guess := thermalOf(t, rep, "U1")
	if want := 5*wifiAvgA + 1.7*0.0003; math.Abs(guess.PowerW-want) > 0.02 {
		t.Errorf("assumed: %.3f W, want %.3f", guess.PowerW, want)
	}
	if got := codes(rep.Findings, "thermal.module"); len(got) != 0 {
		t.Errorf("a normal module is reported: %v", got)
	}
	for _, c := range []struct {
		amps float64
		code string
	}{{0.05, ""}, {0.12, ""}, {0.2, "thermal.module.set"}} {
		sc := infer(t, parts...)
		for i := range sc.Loads {
			if sc.Loads[i].Assumed = false; sc.Loads[i].Ref == "U1" {
				sc.Loads[i].CurrentA = c.amps
			}
		}
		rep := runParts(t, sc, parts...)
		p := thermalOf(t, rep, "U1")
		if want := 5*c.amps + 1.7*0.0003; math.Abs(p.PowerW-want) > 0.05*want+0.01 {
			t.Errorf("%g A: %.3f W, want %.3f", c.amps, p.PowerW, want)
		}
		got := ""
		for _, f := range rep.Findings {
			if strings.HasPrefix(f.Code, "thermal.m") || strings.HasPrefix(f.Code, "thermal.over") {
				got += f.Code
			}
		}
		if got != c.code {
			t.Errorf("%g A: finding %q, want %q (module at %.0f °C)", c.amps, got, c.code, p.JunctionC)
		}
	}
}

// ---- placement ----

func TestCourtyardCases(t *testing.T) {
	r := func(ref string, x, y float64) tpart {
		return tpart{ref: ref, value: "10k", lib: "Resistor_SMD:R_0805", x: x, y: y, smd: true, pads: []string{"", ""}, court: [2]float64{3.4, 1.9}}
	}
	with := func(p tpart, f func(*tpart)) tpart { f(&p); return p }
	mod := superMini("+5V", "+3V3")
	mod.court = [2]float64{24, 18.5}
	twice := with(r("R2", 21, 20), func(p *tpart) { p.extra = `(fp_rect (start -0.9 -0.95) (end 2.5 0.95) (layer "F.CrtYd"))` })
	open := with(r("R2", 21, 20), func(p *tpart) {
		p.court, p.extra = [2]float64{}, `(fp_line (start -0.9 -0.95) (end 2.5 -0.95) (layer "F.CrtYd"))`
	})
	logo := tpart{ref: "G1", value: "LOGO", lib: "x:Logo", x: 20.5, y: 20}
	for _, c := range []struct {
		name         string
		parts        []tpart
		clash, under string
	}{
		{"overlap", []tpart{r("R1", 20, 20), r("R2", 21, 20)}, "R1/R2", ""},
		{"apart", []tpart{r("R1", 20, 20), r("R2", 26, 20)}, "", ""},
		{"touching edges", []tpart{r("R1", 20, 20), r("R2", 23.4, 20)}, "", ""},
		{"opposite sides", []tpart{r("R1", 20, 20), with(r("R2", 21, 20), func(p *tpart) { p.back = true })}, "", ""},
		{"alternative part not fitted", []tpart{r("R1", 20, 20), with(r("R2", 21, 20), func(p *tpart) { p.dnp = true })}, "", ""},
		{"logo without courtyard", []tpart{r("R1", 20, 20), logo}, "", ""},
		{"courtyard drawn twice", []tpart{r("R1", 20, 20), twice}, "R1/R2", ""},
		{"courtyard not closed", []tpart{r("R1", 20, 20), open}, "R1/R2", ""},
		{"resistor under the module", []tpart{mod, r("R1", 28, 47)}, "", "U1/R1"},
		{"two under the module", []tpart{mod, r("R1", 28, 47), r("R2", 34, 47)}, "", "U1/R1/R2"},
		{"on the header pins", []tpart{mod, r("R1", 25, 40)}, "U1/R1", ""},
		{"tall part under the module", []tpart{mod, with(r("C1", 28, 47), func(p *tpart) { p.lib = "Capacitor_THT:CP_Radial_D8.0mm" })}, "U1/C1", ""},
		{"under a soldered module", []tpart{with(mod, func(p *tpart) { p.note = "" }), r("R1", 28, 47)}, "U1/R1", ""},
	} {
		fs := checkDFM(parse(t, c.parts...), FabProfiles["jlcpcb-standard"])
		if got := strings.Join(codes(fs, "dfm.courtyard"), " "); got != c.clash {
			t.Errorf("%s: overlap %q, want %q", c.name, got, c.clash)
		}
		if got := strings.Join(codes(fs, "dfm.undermodule"), " "); got != c.under {
			t.Errorf("%s: under module %q, want %q", c.name, got, c.under)
		}
	}
}

// The courtyard must follow the footprint when it is turned: a long part at 45° next to a corner.
func TestRotatedCourtyard(t *testing.T) {
	src := func(x, y float64) string {
		return boardSrc(tpart{ref: "R1", value: "0", lib: "x:y", x: x, y: y, smd: true, pads: []string{""}, court: [2]float64{2, 2}})
	}
	long := `(footprint "x:long" (layer "F.Cu") (at 40 40 45) (property "Reference" "U9") (fp_rect (start -10 -1) (end 10 1) (layer "F.CrtYd")))`
	hits := 0
	for _, p := range [][2]float64{{46, 34}, {34, 46}, {46, 46}, {34, 34}} {
		s := src(p[0], p[1])
		b, err := kicad.ParseBoard(s[:len(s)-1] + long + ")")
		if err != nil {
			t.Fatal(err)
		}
		hits += len(codes(checkDFM(b, FabProfiles["jlcpcb-standard"]), "dfm.courtyard"))
	}
	if hits != 2 { // on one diagonal only
		t.Errorf("%d of 4 corners hit, want 2", hits)
	}
}
