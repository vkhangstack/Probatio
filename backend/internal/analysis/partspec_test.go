package analysis

import (
	"math"
	"strings"
	"testing"

	"boardcheck/internal/kicad"
)

func TestSpecMatching(t *testing.T) {
	for _, c := range []struct{ value, lib, want string }{
		{"AO3400A", "Package_TO_SOT_SMD:SOT-23", "AO3400A"},
		{"ao3400a", "Package_TO_SOT_SMD:SOT-23", "AO3400A"},
		{"AO3400A N-MOSFET", "Package_TO_SOT_SMD:SOT-23", "AO3400A"},
		{"AO3400", "Package_TO_SOT_SMD:SOT-23", "AO3400"}, // another part
		{"AO3401A", "Package_TO_SOT_SMD:SOT-23", "AO3401A"},
		{"AO3401", "Package_TO_SOT_SMD:SOT-23", "AO3401"},
		{"AO3400A", "Package_SO:SOIC-8", ""}, // not its package
		{"AO4407A", "Package_SO:SOIC-8_3.9x4.9mm_P1.27mm", "AO4407A"},
		{"B5819W", "Diode_SMD:D_SOD-123", "B5819W"},
		{"B5819W-7-F", "Diode_SMD:D_SOD-123", "B5819W"},
		{"B5819W", "Diode_SMD:D_SOD-123F", ""},
		{"B5819WS", "Diode_SMD:D_SOD-323", ""},
		{"SS14 / B5819W", "Diode_SMD:D_SOD-123", "B5819W"}, // the footprint decides
		{"SS14 / B5819W", "Diode_SMD:D_SMA", "SS14"},
		{"SS14 / B5819W", "Diode_SMD:D_SOD-323", ""},
		{"SS14/SS34", "x:D_SMA or D_SMC", ""}, // two candidates: unknown
		{"SS34", "Diode_SMD:D_SMA", ""},       // Vishay's is SMC
		{"SS34", "Diode_SMD:D_SMC", "SS34"},
		{"R-78E5.0-1.0", "Converter_DCDC:Converter_DCDC_RECOM_R-78E-0.5_THT", "R-78E5.0-1.0"},
		{"R-78E5.0-0.5", "Converter_DCDC:Converter_DCDC_RECOM_R-78E-0.5_THT", "R-78E5.0-0.5"},
		{"R-78E3.3-0.5", "Converter_DCDC:Converter_DCDC_RECOM_R-78E-0.5_THT", ""},
		{"ADS1115IDGS", "Package_SO:TSSOP-10_3x3mm_P0.5mm", "ADS1113/4/5 (VSSOP)"},
		{"ADS1115IRUG", "Package_DFN_QFN:Texas_X2QFN-10", ""},
		{"T3.15A 5x20mm", "Fuse:Fuseholder_Cylinder-5x20mm", "FST 5x20 T 3.15 A (0034.3122)"},
		{"F3.15A 5x20mm", "Fuse:Fuseholder_Cylinder-5x20mm", ""},
		{"T3.15A", "Fuse:Fuse_1206", ""},
		{"10k", "Resistor_SMD:R_0805", ""},
		{"", "", ""},
	} {
		got := ""
		if s := specFor(&kicad.Footprint{Value: c.value, Lib: c.lib}); s != nil {
			got = s.Part
		}
		if got != c.want {
			t.Errorf("%q on %s: %q, want %q", c.value, c.lib, got, c.want)
		}
	}
}

// Values as they are written on real boards, with KiCad's footprint names.
func TestLibraryNames(t *testing.T) {
	const (
		sot23  = "Package_TO_SOT_SMD:SOT-23"
		sot235 = "Package_TO_SOT_SMD:SOT-23-5"
		sot223 = "Package_TO_SOT_SMD:SOT-223-3_TabPin2"
		dpak   = "Package_TO_SOT_SMD:TO-252-2"
		to263  = "Package_TO_SOT_SMD:TO-263-5_TabPin3"
		to220  = "Package_TO_SOT_THT:TO-220-3_Vertical"
		soic   = "Package_SO:SOIC-8_3.9x4.9mm_P1.27mm"
		soicEP = "Package_SO:TI_SO-PowerPAD-8"
		sma    = "Diode_SMD:D_SMA"
		smb    = "Diode_SMD:D_SMB"
		smc    = "Diode_SMD:D_SMC"
		sod    = "Diode_SMD:D_SOD-123"
		do41   = "Diode_THT:D_DO-41_SOD81_P10.16mm_Horizontal"
		do201  = "Diode_THT:D_DO-201AD_P15.24mm_Horizontal"
		fuse   = "Fuse:Fuseholder_Cylinder-5x20mm_Schurter_0031_8201_Horizontal_Open"
	)
	for _, c := range []struct{ value, lib, want string }{
		{"AO3401A", sot23, "AO3401A"}, {"AO3407A", sot23, "AO3407A"}, {"AO3401A", sot235, ""},
		{"SI2302CDS-T1-GE3", sot23, "SI2302CDS"}, {"SI2302", sot23, ""}, {"SI2307CDS", sot23, "SI2307CDS"},
		{"IRLML6402TRPBF", sot23, "IRLML6402"}, {"IRLML6344", sot23, "IRLML6344"}, {"2N7002", sot23, "2N7002"},
		{"2N7002K", sot23, "2N7002K"}, {"2N7002E", sot23, ""}, {"BSS138", sot23, "BSS138"}, {"DMG2305UX-7", sot23, "DMG2305UX"},
		{"AO4435", soic, "AO4435"}, {"SI4435DDY-T1-GE3", soic, "SI4435DDY"}, {"FDS4435BZ", soic, "FDS4435BZ"},
		{"AOD4184A", dpak, "AOD4184A"}, {"AOD4184A", "Package_TO_SOT_SMD:TO-263-2", ""},
		{"IRLZ44N", to220, "IRLZ44N"}, {"IRF3205PBF", to220, "IRF3205"}, {"IRF9540N", to220, "IRF9540N"}, {"IRLZ44", to220, ""},
		{"SS24", smb, "SS22/SS23/SS24"}, {"SS24", sma, ""}, {"SS36", smc, "SS35/SS36"}, {"SS16", sma, "SS15/SS16"},
		{"SS14-E3/61T", sma, "SS14"},
		{"1N4007", do41, "1N4001…1N4007"}, {"1N4148", do41, ""}, {"1N5819", do41, "1N5819"}, {"1N5822", do201, "1N5822"},
		{"1N5819HW", sod, "1N5819HW"}, {"1N5819HW-7-F", sod, "1N5819HW"}, {"B5817W", sod, "B5817W"},
		{"1N4148W", sod, "1N4148W/BAV16W"}, {"BAT54S", sot23, "BAT54/A/C/S"}, {"S1M", sma, "S1M"}, {"ES1D", sma, "ES1A…ES1D"},
		{"AMS1117-3.3", sot223, "AMS1117"}, {"AMS1117", sot223, "AMS1117"}, {"AMS1117-3.3", soic, ""},
		{"LM1117-3.3", sot223, "LM1117 (SOT-223)"}, {"LM1117DT-3.3/NOPB", dpak, "LM1117 (TO-252)"},
		{"LM1117MP-3.3", sot223, "LM1117 (SOT-223)"}, {"TLV1117-33", sot223, "TLV1117 (SOT-223)"}, {"TLV1117LV33", sot223, "TLV1117LV"},
		{"NCP1117ST33T3G", sot223, "NCP1117 (SOT-223)"}, {"AP2112K-3.3", sot235, "AP2112K"}, {"AP2112K-3.3TRG1", sot235, "AP2112K"},
		{"TLV75533PDBV", sot235, "TLV755P (SOT-23-5)"}, {"TLV75733PDBVR", sot235, "TLV757P (SOT-23-5)"}, {"TLV70033DDCR", "Package_TO_SOT_SMD:TSOT-23-5", "TLV700 (SOT-23-5)"},
		{"LP5907MFX-3.3", sot235, "LP5907 (SOT-23-5)"}, {"LP2985-3.3", sot235, "LP2985 (SOT-23-5)"}, {"MCP1700-3302E", sot23, "MCP1700"},
		{"UA78L05", "Package_TO_SOT_SMD:SOT-89-3", "UA78L (SOT-89)"}, {"LM317", sot223, "LM317 (SOT-223)"}, {"LM317T", to220, "LM317 (TO-220)"},
		{"LM2596S-5.0", to263, "LM2596"}, {"LM2596S-ADJ", to263, "LM2596"}, {"LM2576HVS-12", to263, "LM2576 (TO-263)"},
		{"TPS54331DR", soic, "TPS54331 (SOIC-8)"}, {"TPS5430DDA", soicEP, "TPS5430"}, {"TPS563201DDCR", "Package_TO_SOT_SMD:SOT-23-6", "TPS563201"},
		{"AP63203WU", "Package_TO_SOT_SMD:TSOT-23-6", "AP63200/1/3/5"}, {"TPS62162DSG", "Package_SON:WSON-8-1EP_2x2mm_P0.5mm_EP0.9x1.6mm", "TPS62160/1/2/3 (WSON)"},
		{"INA219AIDCN", "Package_TO_SOT_SMD:SOT-23-8", "INA219"}, {"INA226AIDGSR", "Package_SO:VSSOP-10_3x3mm_P0.5mm", "INA226"},
		{"ADS1015IDGS", "Package_SO:TSSOP-10_3x3mm_P0.5mm", "ADS1013/4/5"}, {"LM393", soic, "LM393/LM293/LM2903"},
		{"BSS84", sot23, "BSS84"}, {"IRLML6401TRPBF", sot23, "IRLML6401"}, {"IRF540N", to220, "IRF540N"}, {"IRF540", to220, "IRF540"}, {"IRFZ44NPBF", to220, "IRFZ44N"},
		{"IRLR7843", dpak, "IRLR7843"}, {"B240A-13-F", sma, "B220A/B230A/B240A"}, {"B240", smb, "B220/B230/B240"}, {"B340A", sma, "B320A/B330A/B340A"}, {"B340", smc, "B320/B330/B340"},
		{"MBR0520LT1G", sod, "MBR0520L"}, {"1N5408", do201, "1N5400…1N5408"}, {"UF4007", do41, "UF4005…UF4007"}, {"1N4148", "Diode_THT:D_DO-35_SOD27_P7.62mm_Horizontal", "1N4148"},
		{"L7805CV", to220, "L78 (TO-220)"}, {"L7805CDT-TR", dpak, "L78 (TO-252)"}, {"L7805", to220, "L78 (TO-220)"}, {"L78M05CDT", dpak, "L78M (TO-252)"}, {"LM7805", to220, "LM7805/LM7812/LM7815 (TO-220)"},
		{"MC7805CT", to220, "MC7800"}, {"LD1117S33TR", sot223, "LD1117 (SOT-223)"}, {"LD1117-3.3", sot223, "LD1117 (SOT-223)"}, {"LDL1117S33R", sot223, "LDL1117"}, {"AP2204K-3.3", sot235, "AP2204"},
		{"AP7333-33SAG-7", sot23, "AP7333"}, {"MIC5219-3.3YM5", sot235, "MIC5219 (SOT-23-5)"}, {"MCP1825S-3302E/DB", sot223, "MCP1825S/MCP1825 (SOT-223)"},
		{"TPS54360DDA", soicEP, "TPS54360"}, {"TPS5450DDAR", soicEP, "TPS5450"}, {"TPS54302DDCR", "Package_TO_SOT_SMD:SOT-23-6", "TPS54302"}, {"LMR33630ADDAR", soicEP, "LMR33630 (SO-8)"},
		{"AP62200WU-7", "Package_TO_SOT_SMD:TSOT-23-6", "AP62200/AP62201 (TSOT-26)"}, {"AP62200TWU-7", "Package_TO_SOT_SMD:TSOT-23-6", "AP62200T (TSOT-26)"}, {"LM2575S-5.0", to263, "LM2575-N"},
		{"NE555DR", soic, "NE555"}, {"LM358DR", soic, "LM358"}, {"MCP23017-E", soic, "MCP23017/MCP23S17"}, {"BME280", "Package_LGA:Bosch_LGA-8_2.5x2.5mm", "BME280"}, {"24LC256-I", soic, "24LC256"},
		{"T2A", fuse, "FST 5x20 T 2 A (0034.3120)"}, {"T500mA 250V", fuse, "FST 5x20 T 0.5 A (0034.3114)"}, {"T6,3A", fuse, "FST 5x20 T 6.3 A (0034.3125)"},
		{"T10A", fuse, "FST 5x20 T 10 A (0034.3127)"}, {"F2A", fuse, ""}, {"T7A", fuse, ""},
	} {
		got := ""
		if s := specFor(&kicad.Footprint{Value: c.value, Lib: c.lib}); s != nil {
			got = s.Part
		}
		if got != c.want {
			t.Errorf("%q on %s: %q, want %q", c.value, c.lib, got, c.want)
		}
	}
}

func spec(t *testing.T, part string) *PartSpec {
	t.Helper()
	for _, s := range partSpecs {
		if s.Part == part {
			return s
		}
	}
	t.Fatalf("no %s", part)
	return nil
}

func TestSpecCurves(t *testing.T) {
	near := func(what string, got, want, tol float64) {
		t.Helper()
		if math.Abs(got-want) > tol {
			t.Errorf("%s: %.4f, want %.4f", what, got, want)
		}
	}
	d := spec(t, "1N5819HW")
	for amps, want := range map[float64]float64{0.01: 0.32, 0.1: 0.32, 0.316: 0.385, 1: 0.45, 3: 0.75} {
		v, ok := d.vf(amps)
		if !ok {
			t.Errorf("no VF at %g A", amps)
		}
		near("VF", v, want, 0.001)
	}
	if _, ok := d.vf(4); ok {
		t.Error("VF past the last datasheet point is a guess")
	}
	n := spec(t, "AO3400A")
	for vgs, want := range map[float64]float64{2.5: 0.048, 3.3: 0.048, 4.5: 0.032, 5: 0.032, 12: 0.0265} {
		r, ok := n.ron(vgs)
		if !ok {
			t.Errorf("no Ron at %g V", vgs)
		}
		near("Ron", r, want, 1e-9)
	}
	if _, ok := n.ron(1.8); ok {
		t.Error("Ron is not specified at 1.8 V")
	}
	if _, ok := spec(t, "AO4407A").ron(5); ok {
		t.Error("AO4407A is not specified at 5 V")
	}
	e := spec(t, "R-78E5.0-1.0").Eff
	near("12 V full load", e.at(12, 1), 0.91, 1e-9)
	near("8 V full load, table", e.at(8, 1), 0.93, 1e-9)
	near("28 V full load, table", e.at(28, 1), 0.85, 1e-9)
	near("between inputs", e.at(18, 1), (0.91+0.86)/2, 1e-9)
	near("between loads", e.at(12, 0.15), 0.855, 1e-9)
	near("very light load", e.at(12, 0.001), 0.84, 1e-9)
	near("overload", e.at(12, 2), 0.91, 1e-9)
	near("input out of range", e.at(40, 1), 0.85, 1e-9)
}

// A mistake in parts.json must stop the build with a message that finds it.
func TestPartsFile(t *testing.T) {
	if len(partSpecs) == 0 {
		t.Fatal("empty library")
	}
	const head = `"part":"X1","maker":"M","url":"https://x/y.pdf","match":"X1"`
	for _, c := range []struct{ name, json, err string }{
		{"smallest entry", `{` + head + `}`, ""},
		{"all kinds", `{` + head + `,"package":"SOT-23","vf":[{"a":1,"v":0.5}],"ron":[{"vgs":4.5,"ohm":0.03}],"maxA":1,"note":"n"}`, ""},
		{"typo in a field", `{` + head + `,"maxTj":150}`, "maxTj"},
		{"missing comma", `{` + head + "\n" + `"maxA":1}`, "line 2"},
		{"no datasheet", `{"part":"X1","maker":"M","match":"X1"}`, "url"},
		{"no maker", `{"part":"X1","url":"https://x","match":"X1"}`, "required"},
		{"bad pattern", `{"part":"X1","maker":"M","url":"https://x","match":"X1("}`, "match"},
		{"milliohms", `{` + head + `,"ron":[{"vgs":10,"ohm":265}]}`, "not mΩ"},
		{"millivolts", `{` + head + `,"vf":[{"a":1,"v":450}]}`, "volts"},
		{"currents out of order", `{` + head + `,"vf":[{"a":1,"v":0.5},{"a":0.1,"v":0.3}]}`, "rising"},
		{"efficiency as a fraction", `{` + head + `,"efficiency":{"ratedA":1,"curves":[{"vin":12,"pct":[0.8,0.8,0.8,0.8,0.8,0.8,0.8,0.8,0.8,0.8]}]}}`, "percentage"},
		{"missing loads", `{` + head + `,"efficiency":{"ratedA":1,"curves":[{"vin":12,"pct":[80,90]}]}}`, "10 values"},
		{"negative", `{` + head + `,"maxA":-1}`, "negative"},
		{"twice", `{` + head + `},{` + head + `}`, "twice"},
		{"null", `null`, "null"},
	} {
		_, err := parseParts([]byte(`{"parts":[` + c.json + `]}`))
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.err)
		}
	}
}

// One curve only: the input voltage does not matter.
func TestSingleEfficiencyCurve(t *testing.T) {
	specs, err := parseParts([]byte(`{"parts":[{"part":"X","maker":"M","url":"https://x","match":"X","efficiency":{"ratedA":2,"curves":[{"vin":12,"pct":[80,81,82,83,84,85,86,87,88,89]}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, vin := range []float64{5, 12, 24} {
		if got := specs[0].Eff.at(vin, 1); math.Abs(got-0.84) > 1e-9 {
			t.Errorf("%g V: %g", vin, got)
		}
	}
}

func param(ps []Param, ref, kind string) Param {
	for _, p := range ps {
		if p.Ref == ref && p.Kind == kind {
			return p
		}
	}
	return Param{}
}

func TestParamSources(t *testing.T) {
	d11 := diode("D11", "/VMOD", "+5V")
	d11.value = "SS14 / B5819W"
	parts := []tpart{dcIn, buck, probe, adc, superMini("/VMOD", "+3V3"), d11}
	rep := runParts(t, Scenario{}, parts...)
	check := func(rep *Report, ref, kind, src string) Param {
		t.Helper()
		p := param(rep.Params, ref, kind)
		if p.Source != src || (src == "datasheet") != (p.URL != "") {
			t.Errorf("%s %s: %+v, want %s", ref, kind, p, src)
		}
		return p
	}
	check(rep, "U2", "efficiency", "datasheet")
	check(rep, "U3", "current", "datasheet")
	check(rep, "U1", "current", "assumed")
	if p := check(rep, "D11", "vf", "datasheet"); math.Abs(p.Value-0.6) > 0.002 || !strings.Contains(p.Part, "B5819W") {
		t.Errorf("D11: %+v", p)
	}
	for _, r := range rep.Scenario.Rails {
		if want := map[string]float64{"+5V": 1, "/VMOD": 1, "+3V3": boardLDOLeft}[r.Net]; want > 0 && r.MaxCurrentA != want {
			t.Errorf("%s: rated %g A, want %g", r.Net, r.MaxCurrentA, want)
		}
	}
	listed := false
	for _, a := range rep.Scenario.Assumed {
		listed = listed || strings.Contains(a, "D11 is a series diode") && strings.Contains(a, "0.60 V")
	}
	if !listed {
		t.Errorf("the assumption still shows the generic drop: %v", rep.Scenario.Assumed)
	}

	// what the user measured wins, and is shown as theirs
	sc := infer(t, parts...)
	for i := range sc.Regulators {
		switch sc.Regulators[i].Ref {
		case "D11":
			sc.Regulators[i].DropV = 0.31
		case "U2":
			sc.Regulators[i].Efficiency = 0.85
		}
	}
	for i := range sc.Loads {
		if sc.Loads[i].Assumed = false; sc.Loads[i].Ref == "U1" {
			sc.Loads[i].CurrentA = 0.12
		}
	}
	tj := 95.0
	sc.Parts = []PartThermal{{Ref: "U1", MaxTempC: tj}}
	rep = runParts(t, sc, parts...)
	if p := check(rep, "D11", "vf", "user"); p.Value != 0.31 {
		t.Errorf("D11: %+v", p)
	}
	if p := check(rep, "U1", "current", "user"); p.Value != 0.12 {
		t.Errorf("U1: %+v", p)
	}
	if p := check(rep, "U1", "tjmax", "user"); p.Value != tj {
		t.Errorf("U1: %+v", p)
	}
	check(rep, "U2", "efficiency", "assumed") // the generic 85 % of an older scenario
}

// A converter loaded past its rating is reported without the user entering the limit.
func TestDatasheetCurrentLimit(t *testing.T) {
	big := tpart{ref: "U5", value: "SIM800L", x: 60, y: 60, pads: []string{"+5V", "GND"}}
	rep := runParts(t, Scenario{}, dcIn, buck, big)
	for _, f := range rep.Findings {
		if f.ID == "power.budget.+5V" {
			return
		}
	}
	t.Errorf("2 A from a 1 A converter not reported: %+v", rep.Scenario.Rails)
}

func TestExposedPadName(t *testing.T) {
	for lib, want := range map[string]bool{
		"PACKAGE_SO:HTSSOP-16-1EP_4.4X5MM": true, "X:SOIC-8-1EP_3.9X4.9MM": true, "X:SOT89-EP": true,
		"BUZZER_BEEPER:BUZZER_12X9.5RM7.6": false, "X:STEPPER": false, "X:EPCOS": false,
	} {
		if epRe.MatchString(lib) != want {
			t.Errorf("%s: %v", lib, !want)
		}
	}
}
