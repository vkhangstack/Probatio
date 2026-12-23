package analysis

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"boardcheck/internal/bom"
	"boardcheck/internal/geom"
	"boardcheck/internal/kicad"
)

// Module is a plug-in board (ESP32 DevKit, Arduino Nano, …) carried by a pair of
// single-row headers. ERC/DRC see two unrelated connectors; electrically they are
// one part that draws from VIN/5V and may supply 3V3 from its own regulator.
type Module struct {
	Kind     string    `json:"kind"` // esp32-devkit
	Name     string    `json:"name"` // e.g. "ESP32 DevKit (30-pin)"
	Refs     []string  `json:"refs"`
	Pins     int       `json:"pins"`
	RowPitch float64   `json:"rowPitch"` // distance between the two header rows (mm)
	Center   geom.Pt   `json:"center"`
	Axis     float64   `json:"axisDeg"` // direction of the header rows, degrees
	LengthMM float64   `json:"lengthMm"`
	WidthMM  float64   `json:"widthMm"`
	Layer    string    `json:"layer"`
	Height   float64   `json:"socketHeightMm"` // height of the female sockets the module sits on
	VinNet   string    `json:"vinNet,omitempty"`
	V3Net    string    `json:"v3Net,omitempty"`
	GndNet   string    `json:"gndNet,omitempty"`
	VinPin   string    `json:"vinPin,omitempty"` // "J2.15"
	V3Pin    string    `json:"v3Pin,omitempty"`
	Box      geom.Rect `json:"box"`
	UsbEnd   int       `json:"usbEnd"` // +1: USB connector at the far end along Axis, -1: near end
}

// Typical figures for a 30/38-pin ESP32 DevKit (ESP32-WROOM + AMS1117-3.3).
const (
	devkitDrawA     = 0.35 // VIN current with Wi-Fi TX peaks
	devkit3V3Budget = 0.40 // what the on-board 1 A LDO can still give external 3V3 loads after the ESP32 itself
)

var devkitPins = map[int]bool{15: true, 19: true, 20: true} // 30-, 38- and 40-pin DevKits

// header describes a single-row pin header/socket.
type header struct {
	f       *kicad.Footprint
	a, b    geom.Pt // first and last pad
	dir     geom.Pt // unit vector a→b
	n       int
	length  float64
	socketH float64
	esp     bool
}

func singleRow(f *kicad.Footprint) (*header, bool) {
	if !isConnector(f) && bom.Prefix(f.Ref) != "U" && bom.Prefix(f.Ref) != "A" && bom.Prefix(f.Ref) != "M" {
		return nil, false
	}
	var pads []*kicad.Pad
	for _, p := range f.Pads {
		if p.Kind == "thru_hole" {
			pads = append(pads, p)
		}
	}
	if !devkitPins[len(pads)] {
		return nil, false
	}
	sort.Slice(pads, func(i, j int) bool { return natLess(pads[i].Number, pads[j].Number) })
	a, b := pads[0].At, pads[len(pads)-1].At
	L := a.Dist(b)
	if L < 2.54*float64(len(pads)-1)*0.9 || L > 2.54*float64(len(pads)-1)*1.1 {
		return nil, false
	}
	seg := geom.Seg{A: a, B: b}
	for _, p := range pads {
		if seg.DistPt(p.At) > 0.3 {
			return nil, false
		}
	}
	d := b.Sub(a).Mul(1 / L)
	h := &header{f: f, a: a, b: b, dir: d, n: len(pads), length: L, socketH: 8.5}
	lib := strings.ToUpper(f.Lib)
	if strings.Contains(lib, "PINHEADER") {
		h.socketH = 2.5 // module soldered/plugged on male headers
	}
	h.esp = espRe.MatchString(f.Value + " " + f.Lib)
	return h, true
}

var espRe = regexp.MustCompile(`(?i)ESP32|ESP-?32|DEVKIT|NODEMCU|WROOM`)

// DetectModules finds pairs of parallel single-row headers that hold a dev board.
func DetectModules(b *kicad.Board) []Module {
	var hs []*header
	for _, f := range b.Footprints {
		if h, ok := singleRow(f); ok {
			hs = append(hs, h)
		}
	}
	used := map[*header]bool{}
	var out []Module
	for i, h1 := range hs {
		if used[h1] {
			continue
		}
		var best *header
		bestScore := math.Inf(1)
		for _, h2 := range hs[i+1:] {
			if used[h2] || h2.n != h1.n || h2.f.Layer != h1.f.Layer {
				continue
			}
			if math.Abs(h1.dir.X*h2.dir.Y-h1.dir.Y*h2.dir.X) > 0.05 { // not parallel
				continue
			}
			// perpendicular distance between the rows and overlap along the rows
			n := geom.Pt{X: -h1.dir.Y, Y: h1.dir.X}
			gap := math.Abs(h2.a.Sub(h1.a).Dot(n))
			if gap < 20 || gap > 30 {
				continue
			}
			along := math.Abs(h2.a.Sub(h1.a).Dot(h1.dir))
			along2 := math.Abs(h2.b.Sub(h1.a).Dot(h1.dir))
			if math.Min(along, along2) > 3 {
				continue
			}
			sc := math.Abs(gap - 25.4)
			if sc < bestScore {
				best, bestScore = h2, sc
			}
		}
		if best == nil {
			continue
		}
		m := makeModule(h1, best)
		if !(h1.esp || best.esp || m.V3Net != "" && (m.VinNet != "" || h1.esp || best.esp)) {
			continue // two unrelated parallel headers
		}
		used[h1], used[best] = true, true
		out = append(out, m)
	}
	return out
}

func makeModule(h1, h2 *header) Module {
	refs := []string{h1.f.Ref, h2.f.Ref}
	sort.Strings(refs)
	mid := h1.a.Add(h1.b).Add(h2.a).Add(h2.b).Mul(0.25)
	n := geom.Pt{X: -h1.dir.Y, Y: h1.dir.X}
	gap := math.Abs(h2.a.Sub(h1.a).Dot(n))
	m := Module{Kind: "esp32-devkit", Refs: refs, Pins: 2 * h1.n, RowPitch: round(gap, 2), Center: mid,
		Axis: math.Atan2(h1.dir.Y, h1.dir.X) * 180 / math.Pi, Layer: h1.f.Layer, Height: math.Max(h1.socketH, h2.socketH)}
	m.Name = map[int]string{30: "ESP32 DevKit (30-pin)", 38: "ESP32 DevKit (38-pin)", 40: "ESP32 DevKit (40-pin)"}[m.Pins]
	if !h1.esp && !h2.esp {
		m.Kind, m.Name = "devboard", "Plug-in dev board"
	}
	m.LengthMM = math.Max(h1.length+12, map[int]float64{30: 51.5, 38: 55, 40: 58}[m.Pins])
	m.WidthMM = gap + 3
	// pins: VIN/5V, 3V3, GND
	for _, h := range []*header{h1, h2} {
		for _, p := range h.f.Pads {
			if p.Net == "" || strings.HasPrefix(p.Net, "unconnected-") {
				continue
			}
			switch {
			case IsGround(p.Net):
				if m.GndNet == "" {
					m.GndNet = p.Net
				}
			case isNetVolt(p.Net, 3.3):
				if m.V3Net == "" {
					m.V3Net, m.V3Pin = p.Net, p.ID()
				}
			case isNetVolt(p.Net, 5) || isBatteryNet(strings.ToUpper(strings.TrimPrefix(p.Net, "/"))) || strings.Contains(strings.ToUpper(p.Net), "VIN"):
				if m.VinNet == "" {
					m.VinNet, m.VinPin = p.Net, p.ID()
				}
			}
		}
	}
	// On DevKits the VIN pin sits next to the USB connector.
	m.UsbEnd = 1
	for _, h := range []*header{h1, h2} {
		for _, p := range h.f.Pads {
			if p.ID() == m.VinPin && p.At.Sub(mid).Dot(h1.dir) < 0 {
				m.UsbEnd = -1
			}
		}
	}
	// footprint-aligned bounding box
	hl, hw := m.LengthMM/2, m.WidthMM/2
	corners := geom.RotRect(geom.Pt{}, 2*hl, 2*hw, 0)
	bb := geom.EmptyRect()
	c, s := h1.dir.X, h1.dir.Y
	for _, q := range corners {
		bb = bb.Add(geom.Pt{X: mid.X + q.X*c - q.Y*s, Y: mid.Y + q.X*s + q.Y*c})
	}
	m.Box = bb
	return m
}

func isNetVolt(net string, v float64) bool {
	x, ok := NetVoltage(net)
	return ok && math.Abs(x-v) < 0.05
}

// natLess orders pad numbers naturally ("2" < "10").
func natLess(a, b string) bool {
	ia, ea := atoiSafe(a)
	ib, eb := atoiSafe(b)
	if ea && eb {
		return ia < ib
	}
	return a < b
}

func atoiSafe(s string) (int, bool) {
	n := 0
	if s == "" {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
