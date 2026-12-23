// Command probatio validates a PCB + BOM + Gerber package from the command line.
//
//	probatio -pcb board.kicad_pcb [-bom bom.csv] [-gerber fab.zip|dir|files...] [-firmware app.bin] [-scenario s.json] [-json]
//	probatio bench [-port auto|/dev/cu.usbserial-XXXX] [-flash build-dir] [-server URL -revision N]
//
// Exit code: 0 pass, 1 review (warnings), 2 fail (errors), 3 usage/parse error.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"boardcheck/internal/analysis"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/gerber"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "bench" {
		os.Exit(runBench(os.Args[2:]))
	}
	pcb := flag.String("pcb", "", "KiCad .kicad_pcb file (required)")
	bomPath := flag.String("bom", "", "BOM CSV")
	gerb := flag.String("gerber", "", "Gerber zip, directory, or comma-separated files")
	fw := flag.String("firmware", "", "firmware to run against the board: ESP32 .bin, or STM32 .bin/.hex/.elf")
	scen := flag.String("scenario", "", "scenario JSON (rails, loads, regulators, ambient)")
	asJSON := flag.Bool("json", false, "print the full JSON report")
	ambient := flag.Float64("ambient", 0, "ambient temperature °C (overrides scenario)")
	flag.Parse()
	if *pcb == "" {
		flag.Usage()
		os.Exit(3)
	}
	in := analysis.Input{}
	var err error
	if in.PCB, err = os.ReadFile(*pcb); err != nil {
		die(err)
	}
	if *bomPath != "" {
		if in.BOM, err = os.ReadFile(*bomPath); err != nil {
			die(err)
		}
	}
	if *gerb != "" {
		if in.Gerbers, err = loadGerbers(*gerb); err != nil {
			die(err)
		}
	}
	if *fw != "" {
		data, err := os.ReadFile(*fw)
		if err != nil {
			die(err)
		}
		ctx := context.Background()
		if in.Firmware, err = fwsim.Detect(ctx).Run(ctx, filepath.Base(*fw), data, analysis.STM32Part(in.PCB)); err != nil {
			die(err)
		}
	}
	if *scen != "" {
		b, err := os.ReadFile(*scen)
		if err != nil {
			die(err)
		}
		if err := json.Unmarshal(b, &in.Scenario); err != nil {
			die(fmt.Errorf("scenario: %w", err))
		}
	}
	if *ambient != 0 {
		in.Scenario.AmbientC = *ambient
	}
	rep, err := analysis.Run(in)
	if err != nil {
		die(err)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		printText(rep)
	}
	switch rep.Score.Verdict {
	case "fail":
		os.Exit(2)
	case "review":
		os.Exit(1)
	}
}

func loadGerbers(spec string) ([]gerber.File, error) {
	var paths []string
	for _, p := range strings.Split(spec, ",") {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if st.IsDir() {
			es, _ := os.ReadDir(p)
			for _, e := range es {
				if !e.IsDir() {
					paths = append(paths, filepath.Join(p, e.Name()))
				}
			}
		} else {
			paths = append(paths, p)
		}
	}
	var out []gerber.File
	for _, p := range paths {
		d, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, gerber.File{Name: filepath.Base(p), Data: d})
	}
	return out, nil
}

func printText(r *analysis.Report) {
	b := r.Board
	fmt.Printf("Board %.1f × %.1f mm, %d layers, %d parts, %d tracks, %d vias, %d zones  (%d ms)\n", b.WidthMM, b.HeightMM, len(b.CopperLayers), b.Footprints, b.Tracks, b.Vias, b.Zones, r.DurationMS)
	fmt.Printf("Verdict: %s  score %d  (%d errors, %d warnings, %d info)\n\n", strings.ToUpper(r.Score.Verdict), r.Score.Score, r.Score.Errors, r.Score.Warnings, r.Score.Infos)
	if len(r.Scenario.Assumed) > 0 {
		fmt.Println("Assumed operating point (override with -scenario):")
		for _, a := range r.Scenario.Assumed {
			fmt.Println("  -", a)
		}
		fmt.Println()
	}
	if r.Power != nil && len(r.Power.Loads) > 0 {
		fmt.Println("Power delivery:")
		for _, l := range r.Power.Loads {
			fmt.Printf("  %-6s %-10s %6.0f mA  Veff %.3f V  drop %.2f%%  (gnd bounce %.1f mV)\n", l.Ref, l.Net, l.CurrentA*1000, l.EffectiveV, l.DropPct, l.ReturnV*1000)
		}
		fmt.Println()
	}
	if r.Thermal != nil {
		fmt.Printf("Thermal: ambient %.0f °C, hotspot %.1f °C, total %.2f W (copper %.3f W)\n", r.Thermal.AmbientC, r.Thermal.MaxC, r.Thermal.TotalW, r.Thermal.CopperW)
		n := 0
		for _, p := range r.Thermal.Parts {
			if p.PowerW <= 0 {
				continue
			}
			fmt.Printf("  %-6s %.3f W  board %.1f °C  junction %.1f °C  margin %.0f °C   [%s]\n", p.Ref, p.PowerW, p.BoardC, p.JunctionC, p.MarginC, p.Basis)
			if n++; n >= 8 {
				break
			}
		}
		fmt.Println()
	}
	if r.Firmware != nil {
		fmt.Println("Firmware:", r.Firmware.File)
		for _, p := range r.Firmware.Outputs {
			fmt.Printf("  %-7s %-7s %-12s %-10s %5.1f %%  %s\n", p.Name, p.Pin, p.Net, p.Mode, p.PeakPct, p.Drives)
		}
		fmt.Println()
	}
	for _, f := range r.Findings {
		fmt.Printf("[%s] %-8s %s\n", strings.ToUpper(f.Severity[:1]), f.Category, f.Title)
		fmt.Printf("           %s\n", f.Detail)
		if f.Fix != "" {
			fmt.Printf("           fix: %s\n", f.Fix)
		}
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "probatio:", err)
	os.Exit(3)
}
