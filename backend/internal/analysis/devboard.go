package analysis

import (
	"math"
	"regexp"
	"strings"

	"boardcheck/internal/kicad"
	"boardcheck/internal/stm32sim"
)

// Recognising MCU boards and other modules by name, and working out how a dev board drawn as one
// footprint is powered. (A dev board on two separate headers is handled in modules.go.)

const (
	wifiPeakA    = 0.35 // supply current during Wi-Fi TX bursts: sizes the voltage drop
	wifiAvgA     = 0.15 // assumed average with Wi-Fi connected and in use: makes the heat
	boardLDOLeft = 0.25 // what a small dev board's LDO can still give to external 3V3 loads
)

// Connector families whose names contain the name of an MCU board.
var connFamilyRe = regexp.MustCompile(`(?i)pico-?(blade|lock|clasp|flex|spox)|nano-?fit|nano-?pitch`)

var mcuBoardRe = regexp.MustCompile(`(?i)(ESP-?32|ESP-?8266|ESP-?(07|12|01)|DEV-?KIT|ARDUINO|\bNANO|\bPICO|_PICO|_NANO|RP2040[-_ ]?ZERO|STM32|WROOM|WROVER|WEMOS|LOLIN|\bD1[-_ ]?MINI|NODE-?MCU|\bXIAO|TEENSY|PRO[-_ ]?MICRO|PRO[-_ ]?MINI|SUPER[-_ ]?MINI|(BLUE|BLACK)[-_ ]?PILL)`)

// devBoardRe matches complete boards with their own regulator, not bare radio modules or chips.
var devBoardRe = regexp.MustCompile(`(?i)(DEV-?KIT|ARDUINO|\bNANO|\bPICO|_PICO|_NANO|RP2040[-_ ]?ZERO|WEMOS|LOLIN|\bD1[-_ ]?MINI|NODE-?MCU|\bXIAO|TEENSY|PRO[-_ ]?MICRO|PRO[-_ ]?MINI|SUPER[-_ ]?MINI|(BLUE|BLACK)[-_ ]?PILL)`)

// partText is what names a part: its value and its footprint, without misleading connector families.
func partText(f *kicad.Footprint) string {
	return connFamilyRe.ReplaceAllString(f.Value+" "+f.Lib, "")
}

func isMCUBoard(f *kicad.Footprint) bool { return mcuBoardRe.MatchString(partText(f)) }

// mcuLoadA is the peak current of an MCU board or radio module, by name.
func mcuLoadA(f *kicad.Footprint) (float64, bool) {
	v := strings.ToUpper(partText(f))
	switch {
	case regexp.MustCompile(`ESP-?32-?H2`).MatchString(v):
		return 0.14, true // 802.15.4/BLE TX peaks, no Wi-Fi
	case regexp.MustCompile(`ESP-?32|ESP-?8266|ESP-?(07|12|01)|WROOM|WROVER|WEMOS|LOLIN|\bD1[-_ ]?MINI|NODE-?MCU`).MatchString(v):
		return wifiPeakA, true
	case regexp.MustCompile(`PICO[-_ ]?2?[-_ ]?W\b`).MatchString(v):
		return wifiPeakA, true
	}
	if _, ok := stm32sim.FindChip(f.Value + " " + f.Lib); ok {
		return 0.1, true // no radio
	}
	switch {
	case regexp.MustCompile(`STM32|PILL|PICO|RP2040|TEENSY`).MatchString(v):
		return 0.1, true
	case regexp.MustCompile(`ARDUINO|NANO|PRO[-_ ]?(MICRO|MINI)`).MatchString(v):
		return 0.05, true // ATmega
	case mcuBoardRe.MatchString(v):
		return wifiPeakA, true
	}
	return 0, false
}

// peripherals are off-the-shelf modules, by the name on a connector or symbol. First match wins.
var peripherals = []struct {
	re   *regexp.Regexp
	amps float64
}{
	{regexp.MustCompile(`(?i)\b(SIM[789]\d{2}|A76\d{2}|SIM76\d{2}|GSM|GPRS|LTE)`), 2},       // TX bursts
	{regexp.MustCompile(`(?i)\bRELAY[S]?\b.*(MODULE|BOARD)|(MODULE|BOARD).*\bRELAY`), 0.08}, // one coil
	{regexp.MustCompile(`(?i)\b(LORA|SX127\d|SX126\d|RFM9\d|RA-0\d|E32-|NRF24)`), 0.12},
	{regexp.MustCompile(`(?i)\b(TFT|LCD|ILI9\d{3}|ST77\d{2})\b`), 0.1}, // with backlight
	{regexp.MustCompile(`(?i)\b(GPS|GNSS|NEO-?[678]M?)\b`), 0.05},
	{regexp.MustCompile(`(?i)\b(OLED|SSD1306|SH1106)\b`), 0.03},
	{regexp.MustCompile(`(?i)\bMODULE\b`), 0.02}, // pH, TDS, RTC, level shifter…
}

func peripheralLoadA(f *kicad.Footprint) float64 {
	for _, p := range peripherals {
		if p.re.MatchString(f.Value) {
			return p.amps
		}
	}
	return 0
}

// boardSupply says how a dev board drawn as one footprint is powered.
type boardSupply struct {
	f     *kicad.Footprint
	v3Net string
	inNet string  // "" when only its own USB socket can power it
	inV   float64 // voltage of inNet
	inSrc []string
}

// boardInputDropPct is how far a dev board's private input may sag: its 3V3 LDO works down to about 4 V,
// so the 0.4 V of a series diode is by design. It is never stricter than the usual 5 %.
func boardInputDropPct(v float64) float64 { return math.Max(5, math.Floor((v-4)/v*100)) }

var inputPinRe = regexp.MustCompile(`(?i)^\+?(5V0?|VIN|VBUS|VSYS|RAW|VCC_?5V|5V_?IN)\b`)

// boardSupplies finds dev boards that make the 3V3 rail with their own regulator. A 3V3 rail that
// something else on the PCB supplies is left alone: there the board is only a load.
func boardSupplies(b *kicad.Board, padsOnNet map[string][]*kicad.Pad, regs []Regulator, skip map[string]bool) []boardSupply {
	var out []boardSupply
	taken := map[string]bool{}
	for _, f := range b.Footprints {
		if f.DNP || skip[f.Ref] || !isMCUBoard(f) || !(isSocketed(f) || devBoardRe.MatchString(partText(f))) {
			continue
		}
		s := boardSupply{f: f}
		for _, p := range f.Pads {
			if isUsedNet(p.Net) && isNetVolt(p.Net, 3.3) {
				s.v3Net = p.Net
				break
			}
		}
		if s.v3Net == "" || taken[s.v3Net] || len(padsOnNet[s.v3Net]) < 2 {
			continue
		}
		if src, _ := findSource(padsOnNet[s.v3Net], b, regs, s.v3Net, false); len(src) > 0 && src[0] != f.Ref {
			continue
		}
		s.findInput(b, padsOnNet, regs)
		taken[s.v3Net] = true
		out = append(out, s)
	}
	return out
}

func (s *boardSupply) findInput(b *kicad.Board, padsOnNet map[string][]*kicad.Pad, regs []Regulator) {
	for _, p := range s.f.Pads {
		n := p.Net
		if !isUsedNet(n) || IsGround(n) || n == s.v3Net {
			continue
		}
		if v, ok := NetVoltage(n); ok && IsPowerNet(n) && v >= 4 || isBatteryNet(strings.ToUpper(strings.TrimPrefix(n, "/"))) {
			s.inNet, s.inV = n, v
			return // the rail itself is found by its name
		}
	}
	for _, p := range s.f.Pads {
		n := p.Net
		if !isUsedNet(n) || IsGround(n) || n == s.v3Net {
			continue
		}
		if part, far := seriesFeed(b, n, false); part != "" {
			if v, _ := NetVoltage(far); v >= 4 {
				s.inNet, s.inV, s.inSrc = n, v, []string{part}
				return
			}
		}
		if inputPinRe.MatchString(p.Func) {
			if src, conn := findSource(padsOnNet[n], b, regs, n, true); len(src) > 0 {
				s.inNet, s.inV, s.inSrc = n, 5, src
				if conn != nil {
					if v, ok := connectorVoltage(conn.Value); ok {
						s.inV = v
					}
				}
				return
			}
		}
	}
}

// seriesFeed finds a diode, fuse, ferrite, jumper or shunt that feeds net from a named supply rail.
func seriesFeed(b *kicad.Board, net string, fets bool) (ref, from string) {
	for _, f := range b.Footprints {
		if f.DNP || !isSeriesPart(f) {
			continue
		}
		pre := seriesRank(f)
		if (pre == 1 || pre == 3) && !fets { // Q, SW: the net may be a gate or a button
			continue
		}
		on, far := false, ""
		for _, p := range f.Pads {
			if p.Net == net {
				on = on || pre != 7 || isCathode(f, p)
			} else if isUsedNet(p.Net) && !IsGround(p.Net) && IsPowerNet(p.Net) {
				far = p.Net
			}
		}
		if on && far != "" && !strings.Contains(strings.ToUpper(f.Lib+f.Value), "LED") {
			return f.Ref, far
		}
	}
	return "", ""
}

// isCathode reports whether p is a diode's cathode: pad 1 or K of a two-pad diode in KiCad.
func isCathode(f *kicad.Footprint, p *kicad.Pad) bool {
	if fn := strings.ToUpper(p.Func); fn != "" {
		return strings.HasPrefix(fn, "K")
	}
	if len(f.Pads) == 2 {
		return p.Number == "1" || strings.EqualFold(p.Number, "K")
	}
	return p.Number == "3" // common cathode (BAT54C)
}

// averaged replaces assumed Wi-Fi peaks by an average for the heat: bursts last milliseconds, a board
// warms up over minutes. A current the user entered is taken as it is.
func (h heatLoads) averaged() heatLoads {
	h.avg.Loads = append([]Load(nil), h.avg.Loads...)
	for i, l := range h.avg.Loads {
		if isWifiPeak(l) {
			h.avg.Loads[i].CurrentA = wifiAvgA
		}
	}
	return h
}

func isWifiPeak(l Load) bool { return l.Assumed && math.Abs(l.CurrentA-wifiPeakA) < 1e-9 }

// tallRe matches parts that do not fit under a module on ~8.5 mm headers.
var tallRe = regexp.MustCompile(`(?i)(CP_Radial|Relay|Buzzer|TO-220|TO-247|Terminal_?Block|TB_|JST|PinHeader|PinSocket|Converter|Transformer|Fuseholder|BatteryHolder|DIP-\d+.*Socket)`)

// underModule reports whether c fits below the socketed module m: clear of its header pins and not
// known to be tall.
func underModule(m, c *kicad.Footprint) bool {
	if !isSocketed(m) || isSocketed(c) || tallRe.MatchString(c.Lib) {
		return false
	}
	for _, p := range m.Pads {
		if p.Bounds().Overlaps(c.Courtyard) {
			return false
		}
	}
	return true
}
