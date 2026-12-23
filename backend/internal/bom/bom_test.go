package bom

import (
	"reflect"
	"testing"
)

func TestExpandRefs(t *testing.T) {
	got := ExpandRefs("R1, R2 R5-R7,C1")
	want := []string{"R1", "R2", "R5", "R6", "R7", "C1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestParseKiCadGrouped(t *testing.T) {
	csv := "\"Reference\",\"Qty\",\"Value\",\"DNP\",\"Footprint\"\n\"R1,R2\",\"2\",\"4.7k\",\"\",\"R_0805\"\n\"C1\",\"1\",\"100nF\",\"DNP\",\"C_0603\"\n"
	b, err := Parse([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 3 || !b.Lines[2].DNP || b.Lines[1].Ref != "R2" || len(b.Warnings) != 0 {
		t.Fatalf("%+v", b)
	}
}

func TestParseValue(t *testing.T) {
	cases := map[string]float64{"4k7": 4700, "5.1k": 5100, "100nF": 100e-9, "10uF 16V": 10e-6, "0R": 0, "1M": 1e6}
	for s, want := range cases {
		p := "R"
		if s[len(s)-1] == 'F' || s == "10uF 16V" {
			p = "C"
		}
		v := ParseValue(p, s)
		if d := v.Base - want; d > want*1e-9+1e-15 || d < -want*1e-9-1e-15 {
			t.Errorf("%s -> %v want %v", s, v.Base, want)
		}
	}
	if ParseValue("C", "10uF 16V").VRating != 16 {
		t.Error("voltage rating")
	}
}

func TestParseRefsHeader(t *testing.T) {
	csv := "\"Refs\",\"Value\",\"Footprint\",\"Qty\",\"Description\"\n\"C5-C7\",\"100nF\",\"C_0805\",\"3\",\"\"\n\"R1\",\"10k\",\"R_0805\",\"1\",\"\"\n"
	b, err := Parse([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 4 || b.Lines[2].Ref != "C7" || b.Lines[0].Value != "100nF" || len(b.Warnings) != 0 {
		t.Fatalf("%+v", b)
	}
}

func TestParseUnknownHeaderGuessesColumn(t *testing.T) {
	csv := "Qty,Bauteil,Wert\n2,\"R1,R2\",1k\n1,U1,LM7805\n"
	b, err := Parse([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 3 || b.Lines[2].Ref != "U1" {
		t.Fatalf("%+v", b)
	}
}

func utf16le(s string) []byte {
	out := []byte{0xFF, 0xFE}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

// EasyEDA "Export BOM": UTF-16LE, tab-separated, value in "Name".
func TestParseEasyEDA(t *testing.T) {
	tsv := "ID\tName\tDesignator\tFootprint\tQuantity\tManufacturer Part\tManufacturer\tSupplier\tSupplier Part\tPrice\n" +
		"1\t10uF\tC1,C2\tC0805\t2\tCL21A106KAYNNNE\tSAMSUNG\tLCSC\tC15850\t0.01\n" +
		"2\tESP32-WROOM-32E\tU1\tWIFI-SMD_ESP32\t1\tESP32-WROOM-32E(4MB)\tEspressif\tLCSC\tC701341\t3.2\n"
	b, err := Parse(utf16le(tsv))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 3 || b.Lines[1].Ref != "C2" || b.Lines[0].Value != "10uF" || b.Lines[0].MPN != "CL21A106KAYNNNE" || b.Lines[2].LCSC != "C701341" {
		t.Fatalf("%+v", b.Lines)
	}
}

// Altium "Bill of Materials" CSV: value in "Comment", designators space/comma separated.
func TestParseAltium(t *testing.T) {
	csv := "\"Comment\",\"Description\",\"Designator\",\"Footprint\",\"LibRef\",\"Quantity\",\"Manufacturer Part Number 1\"\n" +
		"\"100nF\",\"Capacitor\",\"C1, C3, C5\",\"C0603\",\"Cap\",\"3\",\"GRM188R71H104KA93D\"\n" +
		"\"LM2596S-5.0\",\"Buck\",\"U1\",\"TO-263-5\",\"LM2596\",\"1\",\"LM2596S-5.0/NOPB\"\n"
	b, err := Parse([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Lines) != 4 || b.Lines[2].Ref != "C5" || b.Lines[0].Value != "100nF" || b.Lines[3].MPN != "LM2596S-5.0/NOPB" || len(b.Warnings) != 0 {
		t.Fatalf("%+v %v", b.Lines, b.Warnings)
	}
}
