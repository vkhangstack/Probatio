package analysis

import (
	"fmt"
	"regexp"
	"strings"
)

// Args are the pre-formatted values substituted into a message template.
// Values are strings so every language shows exactly the same numbers.
type Args map[string]string

// Msg is a translatable message: the UI renders Code with Args in the user's
// language; the English rendering is kept alongside for the CLI and the API.
type Msg struct {
	Code string `json:"code"`
	Args Args   `json:"args,omitempty"`
}

type tmpl struct{ T, D, F string }

// Template syntax: {name} is replaced by Args[name]; [[name: text]] is kept only
// when Args[name] is non-empty. The web UI has the same codes in locales/messages.*.ts.
var messagesEN = map[string]tmpl{
	"import.converted":     {T: "Board imported from {tool} via KiCad", D: "The PCB was converted to KiCad format with kicad-cli before analysis ({n} importer message(s)). Footprints without a KiCad 3D model are shown as boxes.", F: "Spot-check the 3D/2D view against your design: polygon pours, keep-outs and custom pad shapes are the usual places where imports differ."},
	"import.warnings":      {T: "{tool} import reported {n} issue(s)", D: "{list}", F: "Results near these items may be inaccurate; fix them in the source design or re-export."},
	"pcb.empty":            {T: "PCB has no footprints", D: "Nothing is placed on this board; only the outline was found."},
	"bom.parse":            {T: "BOM could not be read", D: "{err}"},
	"fab.parse":            {T: "Gerber package could not be read", D: "{err}"},
	"thermal.solver":       {T: "Thermal solver did not fully converge", D: "Results may be inaccurate; try a smaller grid budget."},
	"power.load.unknown":   {T: "Load references unknown part {ref}", D: "The scenario lists a load on a part that is not on the PCB."},
	"power.load.nopin":     {T: "{ref} has no pin on {net}", D: "Check the scenario: this net does not touch the part."},
	"power.nosource":       {T: "No supply entry point for {net}", D: "Could not find where current enters this net; set the rail source in the scenario (e.g. J1)."},
	"power.none":           {T: "Power and heat were not simulated", D: "No supply rail with a load was found, so voltage drop, current and temperature are unknown. The temperatures shown are just ambient.", F: "Enter the supply rails and loads in Operating scenario."},
	"power.divider":        {T: "{ref} is set to {v} V, but {net} is taken as {rail} V", D: "The feedback resistors on the board give {v} V. The simulation used {rail} V.", F: "Check the resistor values, or correct the rail voltage in Operating scenario."},
	"cover.reg":            {T: "{ref} ({value}) was not simulated", D: "{ref} looks like a voltage regulator, but its input and output could not be traced. The current and heat of everything it feeds are missing from this result.", F: "Add it in Operating scenario → Regulators, with its output rail and loads."},
	"cover.voltage":        {T: "Output voltage of {ref} is unknown", D: "{ref} feeds {net}, but neither the net name nor a known feedback divider gives the voltage, so nothing on {net} was simulated.", F: "Add the rail {net} with its voltage in Operating scenario."},
	"cover.outlet":         {T: "Unknown current on {net}: {list}", D: "These connectors take power from {net} for something off the board, and the scenario has no current for them. Voltage drop and heat are too low by whatever they draw.", F: "Enter each connector's highest continuous current in Operating scenario → Loads (0 if it draws nothing)."},
	"cover.dropped":        {T: "The scenario leaves out usual loads: {list}", D: "A list of loads in the scenario replaces the whole inferred list. These parts normally draw current but are not in it.", F: "Add them if they are fitted and powered."},
	"power.solve":          {T: "DC solve failed for {net}", D: "{err}"},
	"power.unreached":      {T: "Load pins not connected to the supply on {net}", D: "No copper path from the source to: {pins}", F: "Route these pins / refill zones."},
	"power.solver":         {T: "DC solver did not fully converge on {net}", D: "Results for this net may be inaccurate."},
	"power.drop":           {T: "IR drop {drop}% at {ref}", D: "{ref} sees {veff} V (supply {vsup} V − ground bounce {vret} V) of nominal {vnom} V at {ma} mA. Limit {limit}%.", F: "Widen the supply/return path, add a pour or parallel vias near the load, or move the regulator closer."},
	"power.rail.badnet":    {T: "Scenario rail {net} is not a usable net", D: "The rail is set on a net that does not exist on the PCB or is an 'unconnected-…' single-pin net, so nothing on it is simulated.", F: "Pick the real supply net (e.g. +BATT, +12V) in Operating scenario → Supply rails."},
	"power.rail.nosource":  {T: "Scenario rail {net} has no source", D: "No part or pin is set as the entry point of this rail, so its voltage drop cannot be simulated.", F: "Set the source to the connector or regulator that feeds it (e.g. J1 or J1.1)."},
	"power.budget":         {T: "Rail {net} over budget", D: "Loads draw {amps} A; source is rated {max} A."},
	"thermal.over":         {T: "{ref} exceeds its temperature limit ({tj} °C > {max} °C)", D: "Dissipating {w} W. Board under part {tb} °C, estimated junction {tj} °C at {amb} °C ambient.", F: "Add copper area / thermal vias under the part, reduce dissipation (switching regulator, lower current), or add airflow/heatsink."},
	"thermal.margin":       {T: "{ref} has only {margin} °C thermal margin", D: "Estimated junction {tj} °C vs limit {max} °C at {w} W. A hotter enclosure or higher ambient will push it over.", F: "Increase copper/thermal vias, check the enclosure ambient."},
	"thermal.module":       {T: "{ref} may run hot: ~{tj} °C with its assumed current (limit {max} °C)", D: "The module plugs into headers, so its {w} W can only leave through thin pins and the air around it: it runs hotter than the board under it ({tb} °C). The average current is assumed. This is a rough estimate.", F: "Enter the module's average current in the scenario, measure its temperature on the real board, and leave vents in the enclosure near it."},
	"thermal.module.set":   {T: "{ref} may run hot: ~{tj} °C (limit {max} °C)", D: "The module plugs into headers, so its {w} W can only leave through thin pins and the air around it: it runs hotter than the board under it ({tb} °C). The contact resistance of the headers is a rough estimate.", F: "Check that the scenario has the module's average current, not its peak. Measure its temperature on the real board and leave vents in the enclosure near it."},
	"thermal.neighbours":   {T: "{n} part(s) pushed past their rating by board heat", D: "These parts dissipate little themselves but sit on copper hotter than their rating (board °C / rating): {list}", F: "Fix the hot sources/bottlenecks above first; then keep electrolytics, LEDs and connectors away from the hotspot."},
	"thermal.board":        {T: "Board hotspot +{rise} °C above ambient", D: "Peak {max} °C. FR-4 (Tg ~130 °C) and nearby electrolytics age quickly above ~85 °C."},
	"bom.value":            {T: "Value differs between BOM and PCB: {ref}", D: "BOM says \"{bom}\", PCB footprint says \"{pcb}\".", F: "Re-export the BOM from the current schematic, or update the footprint value."},
	"bom.fp":               {T: "Footprint differs between BOM and PCB: {ref}", D: "BOM: {bom}, PCB: {pcb}. The assembler will order a part that does not fit the land pattern.", F: "Update PCB from schematic (F8) and re-export BOM."},
	"bom.missing_in_bom":   {T: "{n} placed part(s) are not in the BOM", D: "These footprints have pads on the PCB but no BOM line, so they will not be assembled: {list}", F: "Add them to the BOM, or set 'Exclude from BOM' on the footprint if intentional."},
	"bom.missing_on_pcb":   {T: "{n} BOM line(s) have no footprint on the PCB", D: "BOM references with no matching footprint: {list}", F: "The BOM is stale or the PCB was not updated from the schematic."},
	"bom.no_mpn":           {T: "{n} BOM line(s) without MPN/LCSC part number", D: "Without a manufacturer or supplier part number the assembler picks a substitute; ratings (voltage, power, tolerance) are not guaranteed.", F: "Add an MPN or LCSC column."},
	"bom.consistency":      {T: "BOM consistency", D: "{msg}"},
	"fab.missing.top_cu":   {T: "Missing top copper layer", D: "No top copper file was found in the fabrication package.", F: "Re-plot Gerbers with this layer enabled."},
	"fab.missing.bot_cu":   {T: "Missing bottom copper layer", D: "No bottom copper file was found in the fabrication package.", F: "Re-plot Gerbers with this layer enabled."},
	"fab.missing.outline":  {T: "Missing board outline (Edge.Cuts / profile)", D: "No board outline file was found in the fabrication package.", F: "Re-plot Gerbers with the Edge.Cuts layer enabled."},
	"fab.missing.top_mask": {T: "Missing top solder mask", D: "No top solder mask file was found in the fabrication package.", F: "Re-plot Gerbers with this layer enabled."},
	"fab.missing.bot_mask": {T: "Missing bottom solder mask", D: "No bottom solder mask file was found in the fabrication package.", F: "Re-plot Gerbers with this layer enabled."},
	"fab.missing.drill":    {T: "Missing drill file", D: "The PCB has vias / through-hole pads but no Excellon drill file was provided.", F: "Generate drill files (File → Fabrication Outputs → Drill Files)."},
	"fab.layercount":       {T: "Copper layer count mismatch", D: "PCB has {pcb} copper layers, Gerber package has {gbr}."},
	"fab.duplicate":        {T: "{n} Gerber layers have identical geometry", D: "These files contain the same set of pads and draws, which almost always means a 'Plot on all layers' item (e.g. a footprint or drawing set to all layers) or a wrong layer mapping: {list}", F: "Check Plot dialog → 'Plot on All Layers' selection and re-plot. Open the Gerbers in a viewer before ordering."},
	"fab.outline":          {T: "Gerber outline size differs from PCB", D: "Gerber profile is {gw} × {gh} mm, PCB Edge.Cuts is {pw} × {ph} mm. The Gerbers were probably exported from an older revision.", F: "Re-export Gerbers from the current PCB."},
	"fab.vias":             {T: "Via count differs: {file}", D: "Gerber has {gbr} via pads, PCB has {pcb} vias. The Gerbers do not match this PCB revision.", F: "Re-export Gerbers."},
	"fab.minline":          {T: "Trace narrower than fab minimum: {file}", D: "Smallest drawn copper width {w} mm < {fab} minimum {min} mm."},
	"fab.drill":            {T: "Drill smaller than fab minimum", D: "{file} tool {tool} is {d} mm ({n} holes); {fab} minimum is {min} mm."},
	"fab.pthcount":         {T: "Plated hole count differs from PCB", D: "Drill files contain {gbr} plated holes, PCB has {pcb} (vias + PTH pads).", F: "Re-export drill files; check that 'Merge PTH and NPTH' matches what your fab expects."},
	"fab.npthcount":        {T: "Non-plated hole count differs from PCB", D: "Drill files contain {gbr} NPTH, PCB has {pcb}."},
	"fab.job.minline":      {T: "Design rule min track below fab capability", D: "Board setup allows {v} mm tracks; {fab} needs ≥ {min} mm."},
	"fab.job.space":        {T: "Design rule clearance below fab capability", D: "Board setup allows {v} mm spacing; {fab} needs ≥ {min} mm."},
	"fab.job.thickness":    {T: "Board thickness differs", D: "Job file: {job} mm, PCB: {pcb} mm."},
	"dfm.track":            {T: "Track narrower than fab capability", D: "{w} mm on {layer} (net {net}); {fab} needs ≥ {min} mm."},
	"dfm.viadrill":         {T: "{count} via(s) {size}/{drill} mm: drill below fab minimum", D: "Drill {d} mm < {min} mm (nets: {net}).", F: "Use a larger via drill in Board Setup → Pre-defined Sizes and update the vias."},
	"dfm.annular":          {T: "{count} via(s) {size}/{drill} mm: annular ring below fab minimum", D: "Ring {ring} mm < {min} mm (nets: {net}); drill wander can break out of the pad.", F: "Increase the via pad diameter or reduce the drill, e.g. 0.7/0.35 mm."},
	"dfm.aspect":           {T: "{count} via(s) {size}/{drill} mm: aspect ratio high", D: "{ratio}:1 > {max}:1 (nets: {net}); plating may be thin in the barrel."},
	"dfm.edge":             {T: "Copper too close to board edge", D: "Track on net {net} is {d} mm from the edge (min {min} mm). Routing/V-score can expose or cut it."},
	"dfm.holeedge":         {T: "Hole close to board edge: {pad}", D: "{d} mm from edge (min {min} mm)."},
	"dfm.undermodule":      {T: "Parts sit under the plug-in module {ref}: {list}", D: "They are clear of the header pins, so they fit if they are lower than the header.", F: "Check that each part is lower than the header (about 8.5 mm), and that the module can stay unplugged while you solder them."},
	"dfm.courtyard":        {T: "Courtyard overlap: {a} / {b}", D: "{area} mm² overlap; pick-and-place nozzle or rework access may collide."},
	"conn.split":           {T: "Net split into {n} islands: {net}", D: "Copper does not connect all pads of this net (DRC may have been run with unconnected-items ignored, or zones not refilled): {groups}", F: "Refill zones (B) and route the ratsnest, then re-run DRC."},

	// current bottlenecks, one code per conductor kind
	"current.track":          {T: "Track bottleneck on {net}: {amps} A, +{rise} °C", D: bottleneckD("Track"), F: "Widen the track or add a parallel path / pour."},
	"current.via":            {T: "Via bottleneck on {net}: {amps} A, +{rise} °C", D: bottleneckD("Via"), F: "Use more vias in parallel (stitch) or a larger drill."},
	"current.thermal_relief": {T: "Thermal-relief spoke bottleneck on {net}: {amps} A, +{rise} °C", D: bottleneckD("Thermal-relief spoke"), F: "Use solid zone connection for this pad or wider/more spokes (Zone properties → Pad connections)."},
	"current.pad":            {T: "Pad entry bottleneck on {net}: {amps} A, +{rise} °C", D: bottleneckD("Pad entry"), F: "Widen the track or add a parallel path / pour."},
	"current.pth_barrel":     {T: "PTH barrel bottleneck on {net}: {amps} A, +{rise} °C", D: bottleneckD("PTH barrel"), F: "Use a larger drill or add vias next to the pad."},

	// firmware running against the board
	"fw.crash":             {T: "Firmware crashes in simulation", D: "{line}", F: "Decode the backtrace in the console log. If the code waits for a sensor or another input, note that the simulator has none connected."},
	"fw.notstarted":        {T: "Firmware did not start within {s} s", D: "The simulation ended before the application ran, so nothing can be said about the pins it drives.", F: "Check the boot log in the Firmware tab. On a slow or emulated host, run the native firmware Docker image instead."},
	"fw.reset":             {T: "Firmware resets the chip after {s} s", D: "The chip restarted during the simulation without reporting a crash.", F: "Check for esp_restart(), NVIC_SystemReset() or deep sleep on this path; ignore this if it is intended."},
	"fw.input_only":        {T: "{net} is on GPIO{gpio}, which cannot drive {ref}", D: "{pin} is GPIO{gpio}. GPIO34–39 are input-only, so no firmware can switch {ref} through this pin.", F: "Move {net} to an output-capable pin such as GPIO25, 26, 27, 32 or 33."},
	"fw.flash_pin":         {T: "{net} uses GPIO{gpio}, a flash pin", D: "{pin} is GPIO{gpio}, which the module uses for its own SPI flash. Using it crashes the ESP32.", F: "Move {net} to another pin."},
	"fw.console_pin":       {T: "{net} shares GPIO{gpio} with the USB serial port", D: "{pin} is GPIO{gpio} (UART0). Boot messages and programming toggle this pin.", F: "Move {net} to another pin."},
	"fw.drives_input":      {T: "Firmware uses GPIO{gpio} as an output, but it is input-only", D: "The firmware routed an output to GPIO{gpio}. GPIO34–39 have no output driver, so nothing appears on the pin.", F: "Change the pin in the firmware and on the board."},
	"fw.unconnected":       {T: "Firmware drives GPIO{gpio}, but {pin} is not connected", D: "The firmware uses GPIO{gpio} as {mode}, and the board has no net on that pin. The firmware may be built for a different pin map.", F: "Compare the firmware's pin definitions with the schematic."},
	"fw.wrong_mcu":         {T: "Firmware is for an {built}, which was not found on the board", D: "{file} is an {built} image. No {built} was recognised among the board's parts, so its pins cannot be checked.", F: "Check that the right file was uploaded. If the board does have an {built}, put the part number in the footprint's value."},
	"fw.wrong_family":      {T: "Firmware does not start on {chip}", D: "The firmware never touched the clock controller of {chip}. It is probably built for another STM32 family.", F: "Check the target chip in the firmware project."},
	"fw.swd_pin":           {T: "Firmware drives {gpio}, a debug (SWD) pin", D: "PA13 (SWDIO) and PA14 (SWCLK) are used to program the chip. Once the firmware takes them over, a debugger can only connect while the chip is held in reset.", F: "Use another pin, or keep NRST and BOOT0 accessible."},
	"fw.unconnected.stm32": {T: "Firmware drives {gpio}, but {pin} is not connected", D: "The firmware uses {gpio} as {mode}, and the board has no net on that pin. The firmware may be built for a different board.", F: "Compare the firmware's pin definitions with the schematic."},
	"fw.undriven.stm32":    {T: "Firmware never turns on {ref} ({net}, {gpio})", D: "{net} controls {ref}, but the firmware did not set {gpio} high during the {s} s simulation.", F: "Check the pin in the firmware. This is expected if {ref} is only switched on after an input."},
	"fw.noload.stm32":      {T: "Firmware turns on {ref}, but the scenario has no load for it", D: "{gpio} drives {ref} at up to {duty}% duty. Without a load current, the power and thermal results leave out what {ref} switches.", F: "Add the load current in Operating scenario → Loads."},
	"fw.undriven":          {T: "Firmware never turns on {ref} ({net}, GPIO{gpio})", D: "{net} controls {ref}, but the firmware did not set GPIO{gpio} high during the {s} s simulation.", F: "Check the pin number in the firmware. This is expected if {ref} is only switched on after an input or a network event."},
	"fw.noload":            {T: "Firmware turns on {ref}, but the scenario has no load for it", D: "GPIO{gpio} drives {ref} at up to {duty}% duty. Without a load current, the power and thermal results leave out what {ref} switches.", F: "Add the load current in Operating scenario → Loads."},

	// notes
	"note.fw":             {T: "Firmware: {file} ran for {s} s in QEMU. Inputs read 0, no I2C/SPI devices answer, and Wi-Fi, Bluetooth and the watchdogs are not simulated, so code that waits for them does not progress."},
	"note.fw.duty":        {T: "Heat follows the firmware's PWM duty: {list}. This is the highest duty seen in the simulation; with real inputs it can be higher. Voltage drop and current limits still use the full load current, and a power entered for a part is kept as is."},
	"note.fw.full":        {T: "Power and thermal results use the scenario's full load current: the firmware set no usable PWM duty on a low-side transistor with a load."},
	"note.fw.nosim":       {T: "Firmware: {file} is a valid ESP32 image, but it was not run because this server has no ESP32 QEMU. Only the pin map was checked. Use the firmware or kicad Docker image to simulate it."},
	"note.fw.stm32":       {T: "Firmware: {file} ran for {s} s as {chip} in the built-in STM32 simulator. Inputs follow their pull resistors, ADC readings are 0, no I2C/SPI/UART device answers, and the watchdogs, USB and CAN are not simulated, so code that waits for them does not progress."},
	"note.fw.unsupported": {T: "Firmware: {file} is a valid STM32 image, but {chip} cannot be simulated (supported: F0, F1, F3, F4, F7, G0, G4, L4), so it was not run."},
	"note.fw.nomap.stm32": {T: "Firmware: the pins of {chip} on this board are not known, so GPIOs could not be matched to nets. Use the full part number with its package (STM32F103C8T6) as the value, or update the PCB from the schematic in KiCad so the pads carry pin names."},
	"note.fw.nomap":       {T: "Firmware: no ESP32 with a known pin map was found on the board (30/38-pin DevKit or ESP32-WROOM-32), so GPIOs could not be matched to nets."},
	"note.dc":             {T: "DC solve: resistive network of tracks, vias (plated barrel), thermal-relief spokes and rasterised zone fills at the board temperature; ERC/DRC are not repeated."},
	"note.thermal":        {T: "Thermal: steady-state 2.5D conduction (copper + FR-4 per layer, vias between layers) with convection from both outer faces. Results are first-order estimates (±20–30%) meant to rank risk, not replace measurement."},
	"note.fabonly":        {T: "Fab-package-only check: no PCB source was uploaded, so BOM↔PCB, DFM on copper, power and thermal simulation are skipped. Upload the .kicad_pcb (or Altium .PcbDoc / EasyEDA project) for the full analysis."},
	"note.nobom":          {T: "No BOM supplied: BOM↔PCB cross-check skipped."},
	"note.nogerber":       {T: "No Gerbers supplied: fabrication package cross-check skipped."},
	"note.coupled":        {T: "Copper resistance follows the local board temperature; the DC and thermal solves were repeated until the hotspot settled at {t} °C."},

	// inferred operating point
	"assumed.rail":      {T: "rail {net} = {v} V fed at {src}"},
	"assumed.load":      {T: "load {ref} draws {ma} mA from {net}"},
	"assumed.reg":       {T: "{ref} is a {type} regulator {in} → {out}"},
	"assumed.boardldo":  {T: "{ref} is a dev board: its own LDO makes {out} from {in} (≈{max} mA left for external loads)"},
	"assumed.avg":       {T: "heat of {ref} uses {avg} mA on average; {ma} mA is only a Wi-Fi peak"},
	"assumed.pass":      {T: "{ref} passes {in} → {out} (≈{ron} mΩ)"},
	"assumed.passdiode": {T: "{ref} is a series diode {in} → {out} (≈{v} V drop)"},
	"assumed.module":    {T: "{refs} hold a plug-in {name}"},
	"assumed.rail3v3":   {T: "rail {net} = 3.3 V from the module's on-board LDO at {pin} (≈{max} mA left for external loads)"},

	// how a part's power was obtained
	"basis.user":      {T: "user"},
	"basis.switch":    {T: "pass element: I²·Ron = ({a} A)²×{ron} mΩ"},
	"basis.fet":       {T: "FET conduction: ({a} A)²×{ron} mΩ × {duty}% duty (switching loss not included)"},
	"basis.diode":     {T: "series diode: {a} A × {v} V"},
	"basis.catch":     {T: "catch diode: {a} A × {v} V × {off}% off-time"},
	"basis.switching": {T: "switcher: Pout·(1/η−1), η={eff}%"},
	"basis.board":     {T: "dev board: {vin} V × {ma} mA + ({vin}−{vout} V)·{ext} mA for the 3V3 rail"},
	"basis.linear":    {T: "linear: ({vin}−{vout} V)·{ma} mA"},
	"basis.offboard":  {T: "connector: load power is dissipated off-board"},
	"basis.load":      {T: "load: {v} V × {ma} mA"},
	"basis.led":       {T: "LED: ~2.0 V × {ma} mA"},
	"basis.i2r":       {T: "I²R: ({ma} mA)²×{r}"},
}

func bottleneckD(what string) string {
	return what + " {layer} width {w} mm carries {amps} A ({j} A/mm²; keep below ~35 A/mm²). IPC-2221 predicts +{rise1} °C self-heating; 10 °C rise limit is {limit} A." +
		"[[neck: Short neck ({neck} mm): IPC-2221 assumes a long trace, so the real temperature rise is lower because the pads sink heat, but the voltage drop and fusing risk remain.]]"
}

var (
	optRe = regexp.MustCompile(`\[\[(\w+):(.*?)\]\]`)
	varRe = regexp.MustCompile(`\{(\w+)\}`)
)

// render fills a template.
func render(s string, a Args) string {
	s = optRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := optRe.FindStringSubmatch(m)
		if a[sm[1]] == "" {
			return ""
		}
		return sm[2]
	})
	return varRe.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := a[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

// newFinding builds a finding whose English text comes from its message code.
func newFinding(id, code, category, severity string, a Args) Finding {
	t, ok := messagesEN[code]
	if !ok {
		panic("analysis: unknown message code " + code)
	}
	return Finding{ID: id, Code: code, Args: a, Category: category, Severity: severity, Title: render(t.T, a), Detail: render(t.D, a), Fix: render(t.F, a)}
}

// msgText renders a short message (notes, assumptions, basis) in English.
func msgText(code string, a Args) string {
	t, ok := messagesEN[code]
	if !ok {
		panic("analysis: unknown message code " + code)
	}
	return render(t.T, a)
}

// fm formats a number for message arguments.
func fm(v float64, prec int) string { return fmt.Sprintf("%.*f", prec, v) }

func fi(v int) string { return fmt.Sprint(v) }

func list(ss []string) string { return strings.Join(ss, ", ") }
