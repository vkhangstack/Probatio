package analysis

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"boardcheck/internal/kicad"
)

// Results must not depend on whether the test machine has KiCad.
func init() { installedKicad = func() kicadLib { return nil } }

func TestDescribedAmps(t *testing.T) {
	for desc, want := range map[string]float64{
		"1A Low Dropout regulator, positive, 3.3V fixed output, SOT-223":                                                1,
		"600mA low dropout linear regulator, with enable pin, 3.8V-6V input voltage range":                              0.6,
		"300-mA, Wide Input Voltage, Low-IQ LDO, 1.5V, SOT-23":                                                          0.3,
		"5V 3A Step-Down Voltage Regulator, TO-263":                                                                     3,
		"3.5-60V input, 5V fixed output, 300 mA synchronous step-down switching regulator with 10 μA quiescent current": 0.3,
		"Low-drop Voltage Regulator, Io up to 50mA, Fixed Vo 2.3V, Ignd 3.2uA , SC70.":                                  0.05,
		"40V 1A Schottky Diode, SMA":                                                                                    1,
		"100V 0.15A standard switching diode, MiniMELF":                                                                 0.15,
		"650V, 12A, SiC Schottky Diode, TO-220":                                                                         12,
		// not the current a rail may carry, or not clear
		"Synchronous Boost Regulator, Adjustable Output up to 28V, 250 mA Switch Current Limit": 0,
		"Buck-Boost Converter, 1.8-5.5V Input Voltage, 1A Switch Current, 3.3V Output Voltage":  0,
		"1.5A, step-up/down/inverting switching regulator, 3-40V Vin":                           0,
		"3.3V 500mA/2.5V 250mA Dual Low Drop-out Regulator with Voltage Supervisor":             0,
		"dual 300mA/500mA LDO, MLF-8":                                           0,
		"250kHz to 2MHz, 6A/6A/2A/2A Quad Buck Regulator":                       0,
		"Standard Recovery SMD Rectifier Diodes, IFAV = 2A, IFSM = 50/55A":      0,
		"40V 0.2A Dual Small Signal Schottky Diodes":                            0,
		"400W bidirectional Transient Voltage Suppressor, 5.0Vr, SMA(DO-214AC)": 0,
		"30V Vds, 5.7A Id, N-Channel MOSFET, SOT-23":                            0,
		"Low Dropout Regulator, Adjustable Output":                              0,
		"": 0,
	} {
		if got := describedAmps(desc); got != want {
			t.Errorf("%q: %g A, want %g", desc, got, want)
		}
	}
}

func symbol(name, sheet, desc, filters string) string {
	return "\t(symbol \"" + name + "\"\n\t\t(property \"Reference\" \"U\"\n\t\t\t(at 0 0 0)\n\t\t)\n\t\t(property \"Datasheet\" \"" + sheet +
		"\"\n\t\t)\n\t\t(property \"Description\" \"" + desc + "\"\n\t\t)\n\t\t(property \"ki_fp_filters\" \"" + filters +
		"\"\n\t\t)\n\t\t(symbol \"" + name + "_0_1\"\n\t\t\t(rectangle)\n\t\t)\n\t)\n"
}

func fakeKicad(t *testing.T) kicadLib {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("(kicad_symbol_lib\n\t(version 20251024)\n"+body+")\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Regulator_Linear.kicad_sym",
		symbol("XC6220B331MR", "https://example.com/xc6220.pdf", "700mA LDO regulator, 3.3V", "SOT?23*")+
			symbol("LM7805_TO220", "https://example.com/a.pdf", "Positive 1A 35V Linear Regulator, Fixed Output 5V", "TO?220*")+
			symbol("TWO_A", "https://example.com/a.pdf", "1A linear regulator", "SOT?223*")+
			symbol("TWO_B", "https://example.com/b.pdf", "2A linear regulator", "SOT?223*")+
			symbol("4017", "https://example.com/4017.pdf", "Decade counter", "")+
			symbol("GENERIC", "~", "Generic part", ""))
	write("RF_Module.kicad_symdir/ESP32-S3-WROOM-1.kicad_sym",
		symbol("ESP32-S3-WROOM-1", "https://example.com/s3.pdf", "RF Module, 802.11 b/g/n", "ESP32?S3?WROOM?1*"))
	return readKicadLib(dir)
}

func TestKicadLookup(t *testing.T) {
	lib := fakeKicad(t)
	for _, c := range []struct {
		value, fp, name string
		amps            float64
	}{
		{"XC6220B331MR", "Package_TO_SOT_SMD:SOT-23-5", "XC6220B331MR", 0.7},
		{"xc6220b331mr", "Package_TO_SOT_SMD:SOT-23-5", "XC6220B331MR", 0.7},
		{"XC6220B331MR 3.3V", "SOT-23-5", "XC6220B331MR", 0.7},
		{"XC6220B331MR", "Package_TO_SOT_SMD:SOT-89-3", "", 0}, // another package
		{"XC6220", "Package_TO_SOT_SMD:SOT-23-5", "", 0},
		{"LM7805", "Package_TO_SOT_THT:TO-220-3_Vertical", "LM7805_TO220", 1},
		{"TWO", "Package_TO_SOT_SMD:SOT-223-3_TabPin2", "TWO_A", 0}, // they disagree
		{"4017", "Resistor_SMD:R_0805", "", 0},                      // a number is no part name
		{"GENERIC", "x:y", "", 0},
		{"ESP32-S3-WROOM-1", "RF_Module:ESP32-S3-WROOM-1", "ESP32-S3-WROOM-1", 0},
		{"", "", "", 0},
	} {
		name, amps := "", 0.0
		if p := lib.find(&kicad.Footprint{Value: c.value, Lib: c.fp}); p != nil {
			name, amps = p.name, p.ratedA
		}
		if name != c.name || amps != c.amps {
			t.Errorf("%q on %s: %q %g A, want %q %g A", c.value, c.fp, name, amps, c.name, c.amps)
		}
	}
	for _, l := range []kicadLib{nil, readKicadLib(""), readKicadLib("/no/such/folder")} {
		if l.find(&kicad.Footprint{Value: "LM7805", Lib: "x:TO-220"}) != nil {
			t.Error("found a part without KiCad")
		}
	}
}

// parts.json first, then KiCad, which also links the datasheet behind an assumed figure.
func TestRatedCurrentSources(t *testing.T) {
	lib := fakeKicad(t)
	lib["AMS1117-3.3"] = []*kicadPart{{name: "AMS1117-3.3", ratedA: 9}}
	installedKicad = func() kicadLib { return lib }
	defer func() { installedKicad = func() kicadLib { return nil } }()
	for _, c := range []struct {
		value, fp, source string
		amps              float64
	}{
		{"AMS1117-3.3", "Package_TO_SOT_SMD:SOT-223-3_TabPin2", "datasheet", 1},
		{"XC6220B331MR", "Package_TO_SOT_SMD:SOT-23-5", "kicad", 0.7},
		{"MYSTERY", "Package_TO_SOT_SMD:SOT-23-5", "", 0},
	} {
		amps, src, _, _ := ratedCurrent(&kicad.Footprint{Value: c.value, Lib: c.fp})
		if amps != c.amps || src != c.source {
			t.Errorf("%s: %g A from %q, want %g A from %q", c.value, amps, src, c.amps, c.source)
		}
	}

	ldo := buck
	ldo.value, ldo.lib = "XC6220B331MR", "Package_TO_SOT_SMD:SOT-23-5"
	rep := runParts(t, Scenario{}, dcIn, ldo, probe, adc, superMini("+5V", "+3V3"))
	if p := param(rep.Params, ldo.ref, "rated"); p.Source != "kicad" || p.Value != 0.7 || !strings.Contains(p.URL, "xc6220") {
		t.Errorf("%+v in %+v", p, rep.Params)
	}
	if p := param(rep.Params, ldo.ref, "theta"); p.Source != "assumed" || !strings.Contains(p.URL, "xc6220") {
		t.Errorf("%+v", p)
	}
	if r := rep.Scenario.Regulators; len(r) != 2 || r[0].Type != "linear" || r[0].OutNet != "+5V" {
		t.Errorf("regulators: %+v", r)
	}
}

// With a real KiCad at hand, check that its libraries are still read.
func TestInstalledKicad(t *testing.T) {
	dir := kicadSymbolDir()
	if dir == "" {
		t.Skip("KiCad is not installed")
	}
	lib := readKicadLib(dir)
	if len(lib) < 5000 {
		t.Fatalf("only %d parts in %s", len(lib), dir)
	}
	linear, switching := 0, 0
	for _, ps := range lib {
		for _, p := range ps {
			switch p.regulator {
			case "linear":
				linear++
			case "switching":
				switching++
			}
		}
	}
	if linear < 500 || switching < 300 {
		t.Errorf("only %d linear and %d switching regulators", linear, switching)
	}
	p := lib.find(&kicad.Footprint{Value: "AP2112K-3.3", Lib: "Package_TO_SOT_SMD:SOT-23-5"})
	if p == nil || p.ratedA != 0.6 || p.url == "" {
		t.Errorf("AP2112K-3.3: %+v", p)
	}
}

// Regulators in parts.json are recognised without KiCad.
func TestRegulatorType(t *testing.T) {
	for value, want := range map[string]string{
		"AMS1117-3.3": "linear", "LP5907MFX-3.3": "linear", "LM317": "linear", "LM2940IMP-5.0": "linear", "UA78L05": "linear",
		"TLV75533PDBV": "linear", "MCP1700-3302E": "linear", "AP2112K-3.3": "linear",
		"LM2596S-5.0": "switching", "LM2675M-5.0": "switching", "AP63203WU": "switching", "TPS54331DR": "switching", "R-78E5.0-0.5": "switching",
		"LM358": "", "ESP32-S3-WROOM-1": "", "ADS1115": "", "XC6220B331MR": "", "": "",
	} {
		if got := regulatorType(&kicad.Footprint{Value: value, Lib: "x:SOT"}); got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
}
