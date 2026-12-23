package gerber

import (
	"strings"
	"testing"
)

const gbr = `%TF.FileFunction,Copper,L1,Top*%
%FSLAX46Y46*%
%MOMM*%
%TA.AperFunction,ViaPad*%
%ADD10C,0.600000*%
%TD*%
%ADD11C,0.200000*%
D10*
X1000000Y1000000D03*
D11*
X0Y0D02*
X10000000Y0D01*
M02*
`

const drl = `M48
METRIC
; #@! TA.AperFunction,Plated,PTH,ViaDrill
T1C0.300
%
G90
T1
X1.0Y1.0
X2.0Y2.0
M30
`

func TestGerber(t *testing.T) {
	l := ParseGerber("x.gtl", []byte(gbr))
	if l.Kind != KindCopper || l.Side != SideTop || l.Flashes != 1 || l.Draws != 1 || l.FlashByFn["ViaPad"] != 1 || l.MinDrawW != 0.2 || l.DrawLength != 10 {
		t.Fatalf("%+v", l)
	}
}

func TestDrill(t *testing.T) {
	l := ParseDrill("x-PTH.drl", []byte(drl))
	if l.Hits != 2 || len(l.Tools) != 1 || l.Tools[0].Diameter != 0.3 || l.Plated == nil || !*l.Plated {
		t.Fatalf("%+v", l)
	}
}

// Altium NC drill: .TXT, inch, FILE_FORMAT=2:5, trailing zeros kept.
const altiumDrill = `M48
;Layer_Color=9474304
;FILE_FORMAT=2:5
INCH,LZ
;TYPE=PLATED
T1F00S00C0.01181
T2F00S00C0.04000
%
T01
X0123500Y0045000
X0125000Y0045000
T02
X0200000Y0100000
M30
`

func TestAltiumDrill(t *testing.T) {
	l := ParseDrill("Board-RoundHoles.TXT", []byte(altiumDrill))
	if l.Hits != 3 || len(l.Tools) != 2 || l.Plated == nil || !*l.Plated {
		t.Fatalf("%+v", l)
	}
	if d := l.Tools[0].Diameter; d < 0.299 || d > 0.301 { // 0.01181" = 0.300 mm
		t.Fatalf("tool 1 = %v mm", d)
	}
	if l.BBox == nil || l.BBox.MinX < 31.21 || l.BBox.MinX > 31.23 { // 1.235" = 31.369 mm minus 0.15 mm hole radius
		t.Fatalf("bbox %+v", l.BBox)
	}
}

// EasyEDA drill: METRIC,LZ,000.000 and NPTH in the file name.
func TestEasyEDADrill(t *testing.T) {
	src := "M48\nMETRIC,LZ,000.000\nT01C3.200\n%\nT01\nX010000Y010000\nX090000Y010000\nM30\n"
	l := ParseDrill("Drill_NPTH_Through.DRL", []byte(src))
	if l.Hits != 2 || l.Plated == nil || *l.Plated || l.BBox == nil || l.BBox.MaxX < 91.5 || l.BBox.MaxX > 91.7 {
		t.Fatalf("%+v %+v", l, l.BBox)
	}
}

func TestPackageAltiumNames(t *testing.T) {
	files := []File{
		{Name: "Board.GTL", Data: []byte(gbr)},
		{Name: "Board.GBL", Data: []byte(strings.Replace(gbr, "Copper,L1,Top", "Copper,L2,Bot", 1))},
		{Name: "Board.GKO", Data: []byte("%FSLAX25Y25*%\n%MOIN*%\n%ADD10C,0.00100*%\nD10*\nX0Y0D02*\nX100000Y0D01*\nM02*\n")},
		{Name: "Board.GD1", Data: []byte("%FSLAX25Y25*%\n%MOIN*%\nM02*\n")},
		{Name: "Board-RoundHoles.TXT", Data: []byte(altiumDrill)},
		{Name: "Board.DRR", Data: []byte("drill report")},
		{Name: "Board.EXTREP", Data: []byte("x")},
		{Name: "How-to-order-PCB.txt", Data: []byte("instructions")},
	}
	p, err := ParsePackage(files)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, l := range p.Layers {
		kinds[l.File] = l.Kind
	}
	if kinds["Board.GKO"] != KindProfile || kinds["Board.GD1"] != KindOther || kinds["Board-RoundHoles.TXT"] != KindDrill || kinds["Board.GTL"] != KindCopper || len(p.Skipped) != 3 {
		t.Fatalf("%v skipped=%v", kinds, p.Skipped)
	}
	for _, l := range p.Layers {
		if l.File == "Board.GKO" && (l.Units != "inch" || l.DrawLength < 25.3 || l.DrawLength > 25.5) {
			t.Fatalf("GKO %+v", l)
		}
	}
}
