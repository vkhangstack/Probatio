// Package gerber parses RS-274X Gerber, Excellon drill and Gerber X2 job files
// far enough to verify a fabrication package against the PCB source.
package gerber

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"

	"boardcheck/internal/geom"
)

// Layer kinds.
const (
	KindCopper  = "copper"
	KindMask    = "soldermask"
	KindPaste   = "paste"
	KindSilk    = "silkscreen"
	KindProfile = "profile"
	KindDrill   = "drill"
	KindJob     = "job"
	KindOther   = "other"
	KindUnknown = "unknown"
	SideTop     = "top"
	SideBottom  = "bottom"
	SideInner   = "inner"
)

// Layer is the summary of one Gerber or drill file.
type Layer struct {
	File       string         `json:"file"`
	Kind       string         `json:"kind"`
	Side       string         `json:"side,omitempty"`
	CopperIdx  int            `json:"copperIdx,omitempty"` // L1..Ln
	Plated     *bool          `json:"plated,omitempty"`
	Function   string         `json:"function,omitempty"` // raw TF.FileFunction
	Units      string         `json:"units"`
	BBox       *BBox          `json:"bbox,omitempty"`
	Flashes    int            `json:"flashes"`
	Draws      int            `json:"draws"`
	Regions    int            `json:"regions"`
	FlashByFn  map[string]int `json:"flashByFunction,omitempty"` // TA.AperFunction -> count
	MinDrawW   float64        `json:"minDrawWidth,omitempty"`    // mm, smallest round aperture used for D01 draws
	DrawLength float64        `json:"drawLength,omitempty"`      // mm
	Tools      []DrillTool    `json:"tools,omitempty"`
	Hits       int            `json:"hits"`
	Warnings   []string       `json:"warnings,omitempty"`
}

type BBox struct {
	MinX, MinY, MaxX, MaxY float64
}

func (b *BBox) W() float64 { return b.MaxX - b.MinX }
func (b *BBox) H() float64 { return b.MaxY - b.MinY }

type DrillTool struct {
	Name     string  `json:"name"`
	Diameter float64 `json:"diameter"` // mm
	Hits     int     `json:"hits"`
	Function string  `json:"function,omitempty"`
}

// Job is the subset of a .gbrjob that matters for verification.
type Job struct {
	ProjectName    string    `json:"projectName"`
	SizeX          float64   `json:"sizeX,omitempty"`
	SizeY          float64   `json:"sizeY,omitempty"`
	LayerNumber    int       `json:"layerNumber"`
	BoardThickness float64   `json:"boardThickness"`
	Finish         string    `json:"finish,omitempty"`
	Rules          []JobRule `json:"rules,omitempty"`
	Files          []JobFile `json:"files,omitempty"`
}

type JobRule struct {
	Layers         string  `json:"layers"`
	PadToPad       float64 `json:"padToPad"`
	PadToTrack     float64 `json:"padToTrack"`
	TrackToTrack   float64 `json:"trackToTrack"`
	MinLineWidth   float64 `json:"minLineWidth"`
	TrackToRegion  float64 `json:"trackToRegion"`
	RegionToRegion float64 `json:"regionToRegion"`
}

type JobFile struct {
	Path         string `json:"path"`
	FileFunction string `json:"fileFunction"`
}

// Package is a parsed fabrication set.
type Package struct {
	Layers  []*Layer `json:"layers"`
	Job     *Job     `json:"job,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
}

// File is a raw input file.
type File struct {
	Name string
	Data []byte
}

// ExpandZips flattens any .zip inputs into their member files.
func ExpandZips(in []File) ([]File, error) {
	var out []File
	for _, f := range in {
		if !strings.EqualFold(path.Ext(f.Name), ".zip") {
			out = append(out, f)
			continue
		}
		zr, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() || strings.HasPrefix(path.Base(zf.Name), ".") || strings.Contains(zf.Name, "__MACOSX") {
				continue
			}
			if zf.UncompressedSize64 > 64<<20 {
				return nil, fmt.Errorf("%s: member %s too large", f.Name, zf.Name)
			}
			rc, err := zf.Open()
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(rc, 64<<20))
			rc.Close()
			if err != nil {
				return nil, err
			}
			out = append(out, File{Name: path.Base(zf.Name), Data: data})
		}
	}
	return out, nil
}

// ParsePackage parses all fab files (zips already expanded or not).
func ParsePackage(in []File) (*Package, error) {
	files, err := ExpandZips(in)
	if err != nil {
		return nil, err
	}
	pkg := &Package{}
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f.Name))
		switch {
		case ext == ".gbrjob":
			j, err := ParseJob(f.Data)
			if err != nil {
				pkg.Skipped = append(pkg.Skipped, f.Name+": "+err.Error())
				continue
			}
			pkg.Job = j
		case skipExt[ext] || ext == ".txt" && !looksLikeDrill(f.Data):
			pkg.Skipped = append(pkg.Skipped, f.Name)
		case looksLikeDrill(f.Data):
			pkg.Layers = append(pkg.Layers, ParseDrill(f.Name, f.Data))
		case looksLikeGerber(f.Data):
			pkg.Layers = append(pkg.Layers, ParseGerber(f.Name, f.Data))
		default:
			pkg.Skipped = append(pkg.Skipped, f.Name)
		}
	}
	sort.Slice(pkg.Layers, func(i, j int) bool { return pkg.Layers[i].File < pkg.Layers[j].File })
	return pkg, nil
}

// skipExt are side files that come with Altium/EasyEDA/KiCad fab outputs.
var skipExt = map[string]bool{".pdf": true, ".png": true, ".svg": true, ".csv": true, ".rpt": true, ".rep": true, ".drr": true,
	".apr": true, ".apr_lib": true, ".extrep": true, ".rul": true, ".ldp": true, ".html": true, ".htm": true, ".xls": true, ".xlsx": true,
	".json": true, ".ipc": true, ".pos": true, ".step": true, ".dxf": true, ".log": true, ".md": true, ".ini": true}

func looksLikeGerber(d []byte) bool {
	s := string(d[:min(len(d), 4096)])
	return strings.Contains(s, "%FS") || strings.Contains(s, "%MO") || strings.Contains(s, "G04")
}

func looksLikeDrill(d []byte) bool {
	s := string(d[:min(len(d), 2048)])
	return strings.HasPrefix(strings.TrimSpace(s), "M48") || strings.Contains(s, "\nM48")
}

// ---------------- Gerber ----------------

type aperture struct {
	shape    string
	w, h     float64 // bbox size in file units
	function string
}

// ParseGerber parses an RS-274X file into a Layer summary.
func ParseGerber(name string, data []byte) *Layer {
	L := &Layer{File: name, Kind: KindUnknown, FlashByFn: map[string]int{}, Units: "mm"}
	src := string(data)
	scale := 1.0 // file units -> mm
	intD, decD := 4, 6
	trailing := false
	aps := map[string]*aperture{}
	macros := map[string]bool{}
	var cur *aperture
	var curAp string
	pendingFn := ""
	x, y := 0.0, 0.0
	interp := "G01"
	inRegion := false
	bb := geom.EmptyRect()
	minW := math.Inf(1)
	fnFromTF := ""

	parseCoord := func(s string) float64 {
		neg := strings.HasPrefix(s, "-")
		s = strings.TrimLeft(s, "+-")
		if strings.Contains(s, ".") {
			v, _ := strconv.ParseFloat(s, 64)
			if neg {
				v = -v
			}
			return v * scale
		}
		total := intD + decD
		if trailing {
			for len(s) < total {
				s += "0"
			}
		} else {
			for len(s) < total {
				s = "0" + s
			}
		}
		iv, _ := strconv.ParseInt(s, 10, 64)
		v := float64(iv) / math.Pow10(decD)
		if neg {
			v = -v
		}
		return v * scale
	}

	handleAttr := func(body string) {
		// body like TF.FileFunction,Copper,L1,Top  or TA.AperFunction,SMDPad,CuDef
		switch {
		case strings.HasPrefix(body, "TF.FileFunction,"):
			fnFromTF = strings.TrimPrefix(body, "TF.FileFunction,")
		case strings.HasPrefix(body, "TA.AperFunction,"):
			pendingFn = strings.TrimPrefix(body, "TA.AperFunction,")
		case strings.HasPrefix(body, "TD"):
			pendingFn = ""
		}
	}

	i := 0
	for i < len(src) {
		c := src[i]
		if c == '\n' || c == '\r' || c == ' ' || c == '\t' {
			i++
			continue
		}
		if c == '%' { // extended command block
			end := strings.IndexByte(src[i+1:], '%')
			if end < 0 {
				break
			}
			block := src[i+1 : i+1+end]
			i += end + 2
			for _, cmd := range strings.Split(block, "*") {
				cmd = strings.TrimSpace(cmd)
				if cmd == "" {
					continue
				}
				switch {
				case strings.HasPrefix(cmd, "FS"):
					trailing = strings.Contains(cmd, "FST")
					if xi := strings.Index(cmd, "X"); xi >= 0 && xi+2 < len(cmd) {
						intD, _ = strconv.Atoi(cmd[xi+1 : xi+2])
						decD, _ = strconv.Atoi(cmd[xi+2 : xi+3])
					}
				case cmd == "MOMM":
					scale, L.Units = 1, "mm"
				case cmd == "MOIN":
					scale, L.Units = 25.4, "inch"
				case strings.HasPrefix(cmd, "AM"):
					macros[strings.TrimPrefix(cmd, "AM")] = true
				case strings.HasPrefix(cmd, "AD"):
					code, ap := parseAD(cmd[2:])
					if ap != nil {
						ap.function = pendingFn
						aps[code] = ap
					}
				case strings.HasPrefix(cmd, "T"):
					handleAttr(cmd)
				}
			}
			continue
		}
		end := strings.IndexByte(src[i:], '*')
		if end < 0 {
			break
		}
		cmd := strings.TrimSpace(src[i : i+end])
		i += end + 1
		if cmd == "" {
			continue
		}
		if strings.HasPrefix(cmd, "G04") {
			if k := strings.Index(cmd, "#@! "); k >= 0 {
				handleAttr(strings.TrimSpace(cmd[k+4:]))
			}
			continue
		}
		if cmd == "M02" || cmd == "M00" {
			break
		}
		// strip leading G codes
		for strings.HasPrefix(cmd, "G") {
			j := 1
			for j < len(cmd) && cmd[j] >= '0' && cmd[j] <= '9' {
				j++
			}
			g := cmd[:j]
			switch g {
			case "G01", "G1":
				interp = "G01"
			case "G02", "G2":
				interp = "G02"
			case "G03", "G3":
				interp = "G03"
			case "G36":
				inRegion = true
				L.Regions++
			case "G37":
				inRegion = false
			case "G54", "G55", "G70", "G71", "G90", "G91", "G74", "G75":
				if g == "G70" {
					scale = 25.4
				} else if g == "G71" {
					scale = 1
				}
			}
			cmd = cmd[j:]
		}
		if cmd == "" {
			continue
		}
		// aperture select: Dnn with nn>=10 and no coordinates
		if cmd[0] == 'D' {
			code := cmd[1:]
			if n, err := strconv.Atoi(code); err == nil && n >= 10 {
				curAp = code
				cur = aps[code]
				continue
			}
		}
		// coordinate data
		nx, ny := x, y
		op := ""
		var ii, jj float64
		for k := 0; k < len(cmd); {
			letter := cmd[k]
			k++
			st := k
			for k < len(cmd) && (cmd[k] == '-' || cmd[k] == '+' || cmd[k] == '.' || (cmd[k] >= '0' && cmd[k] <= '9')) {
				k++
			}
			val := cmd[st:k]
			switch letter {
			case 'X':
				nx = parseCoord(val)
			case 'Y':
				ny = parseCoord(val)
			case 'I':
				ii = parseCoord(val)
			case 'J':
				jj = parseCoord(val)
			case 'D':
				op = strings.TrimLeft(val, "0")
			}
		}
		_ = ii
		_ = jj
		switch op {
		case "1": // draw/interpolate
			if !inRegion {
				L.Draws++
				L.DrawLength += math.Hypot(nx-x, ny-y)
				if cur != nil && cur.shape == "C" && cur.w*scale < minW {
					minW = cur.w * scale
				}
				hw := 0.0
				if cur != nil {
					hw = cur.w * scale / 2
				}
				bb = bb.Add(geom.Pt{X: x - hw, Y: y - hw}).Add(geom.Pt{X: nx + hw, Y: ny + hw})
			} else {
				bb = bb.Add(geom.Pt{X: nx, Y: ny})
			}
		case "2":
			if inRegion {
				bb = bb.Add(geom.Pt{X: nx, Y: ny})
			}
		case "3": // flash
			L.Flashes++
			fn := "unspecified"
			w, h := 0.0, 0.0
			if cur != nil {
				w, h = cur.w*scale, cur.h*scale
				if cur.function != "" {
					fn = cur.function
				}
			} else if curAp != "" {
				L.Warnings = appendOnce(L.Warnings, "flash with undefined aperture D"+curAp)
			}
			L.FlashByFn[fn]++
			bb = bb.Add(geom.Pt{X: nx - w/2, Y: ny - h/2}).Add(geom.Pt{X: nx + w/2, Y: ny + h/2})
		}
		_ = interp
		x, y = nx, ny
	}
	if !bb.Empty() {
		L.BBox = &BBox{bb.Min.X, bb.Min.Y, bb.Max.X, bb.Max.Y}
	}
	if !math.IsInf(minW, 1) {
		L.MinDrawW = round4(minW)
	}
	L.DrawLength = round4(L.DrawLength)
	L.Function = fnFromTF
	classify(L)
	if len(L.FlashByFn) == 0 {
		L.FlashByFn = nil
	}
	return L
}

func parseAD(s string) (string, *aperture) {
	// D10C,0.5  D11R,1.2X0.8  D12RoundRect,...  D13O,..  D14P,..
	j := 1
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	code := s[1:j]
	rest := s[j:]
	name, params, _ := strings.Cut(rest, ",")
	ps := strings.Split(params, "X")
	f := func(k int) float64 {
		if k >= len(ps) {
			return 0
		}
		v, _ := strconv.ParseFloat(ps[k], 64)
		return v
	}
	ap := &aperture{shape: name}
	switch name {
	case "C", "P":
		ap.w, ap.h = f(0), f(0)
	case "R", "O":
		ap.w, ap.h = f(0), f(1)
	case "RoundRect": // KiCad: radius, x1,y1..x4,y4
		r := f(0)
		mx, my := 0.0, 0.0
		for k := 1; k+1 < len(ps); k += 2 {
			mx = math.Max(mx, math.Abs(f(k)))
			my = math.Max(my, math.Abs(f(k+1)))
		}
		ap.w, ap.h = 2*(mx+r), 2*(my+r)
	default:
		ap.shape = "macro"
	}
	return code, ap
}

// classify sets Kind/Side/CopperIdx from TF.FileFunction or file name.
func classify(L *Layer) {
	if fn := L.Function; fn != "" {
		parts := strings.Split(fn, ",")
		switch parts[0] {
		case "Copper":
			L.Kind = KindCopper
			if len(parts) > 1 {
				L.CopperIdx, _ = strconv.Atoi(strings.TrimPrefix(parts[1], "L"))
			}
			if len(parts) > 2 {
				L.Side = sideOf(parts[2])
			}
		case "Soldermask":
			L.Kind = KindMask
		case "Paste":
			L.Kind = KindPaste
		case "Legend":
			L.Kind = KindSilk
		case "Profile":
			L.Kind = KindProfile
		case "Plated", "NonPlated":
			L.Kind = KindDrill
			p := parts[0] == "Plated"
			L.Plated = &p
		default:
			L.Kind = KindOther
		}
		if L.Side == "" && len(parts) > 1 && L.Kind != KindCopper {
			L.Side = sideOf(parts[1])
		}
		return
	}
	n := strings.ToLower(L.File)
	ext := path.Ext(n)
	has := func(ss ...string) bool {
		for _, s := range ss {
			if strings.Contains(n, s) {
				return true
			}
		}
		return false
	}
	switch {
	case ext == ".gd1" || ext == ".gg1" || strings.HasPrefix(ext, ".gd") || strings.HasPrefix(ext, ".gg") || has("drill_drawing", "drilldrawing", "drill_guide", "drillguide"):
		L.Kind = KindOther // Altium drill drawing / guide
	case ext == ".gtl" || has("f_cu", "f.cu", "top_copper", "toplayer", "copper_top", "-top.", "_top."):
		L.Kind, L.Side = KindCopper, SideTop
	case ext == ".gbl" || has("b_cu", "b.cu", "bottom_copper", "bottomlayer", "copper_bottom", "-bottom.", "_bottom."):
		L.Kind, L.Side = KindCopper, SideBottom
	case (ext == ".g1" || ext == ".g2" || ext == ".g3" || ext == ".g4" || ext == ".g5" || ext == ".g6" || has("in1_cu", "in2_cu", "inner", "innerlayer", "midlayer")) && !has("gm"):
		L.Kind, L.Side = KindCopper, SideInner
	case ext == ".gts" || has("f_mask", "top_mask", "topsoldermask", "soldermask_top"):
		L.Kind, L.Side = KindMask, SideTop
	case ext == ".gbs" || has("b_mask", "bottom_mask", "bottomsoldermask", "soldermask_bottom"):
		L.Kind, L.Side = KindMask, SideBottom
	case ext == ".gtp" || has("f_paste", "top_paste", "toppaste"):
		L.Kind, L.Side = KindPaste, SideTop
	case ext == ".gbp" || has("b_paste", "bottom_paste", "bottompaste"):
		L.Kind, L.Side = KindPaste, SideBottom
	case ext == ".gto" || has("f_silk", "top_silk", "topsilk", "silkscreen_top"):
		L.Kind, L.Side = KindSilk, SideTop
	case ext == ".gbo" || has("b_silk", "bottom_silk", "bottomsilk", "silkscreen_bottom"):
		L.Kind, L.Side = KindSilk, SideBottom
	case ext == ".gko" || ext == ".gml" || ext == ".gm1" || has("edge_cuts", "edge.cuts", "outline", "profile", "boardoutline", "board_outline", "keepout"):
		L.Kind = KindProfile
	}
	if L.Kind == KindCopper && L.CopperIdx == 0 && L.Side == SideTop {
		L.CopperIdx = 1
	}
}

func sideOf(s string) string {
	switch strings.ToLower(s) {
	case "top":
		return SideTop
	case "bot", "bottom":
		return SideBottom
	case "inr", "inner":
		return SideInner
	}
	return ""
}

// ---------------- Excellon ----------------

// ParseDrill parses an Excellon drill file.
func ParseDrill(name string, data []byte) *Layer {
	L := &Layer{File: name, Kind: KindDrill, Units: "mm"}
	scale := 1.0
	lz := true // leading zeros kept (LZ) -> trailing omitted
	intD, decD := 3, 3
	tools := map[string]*DrillTool{}
	var order []string
	var cur *DrillTool
	pendingFn := ""
	bb := geom.EmptyRect()
	header := true
	routing := false
	fmtFixed := false
	var typePlated *bool
	unitFmt := func(line string) {
		// "METRIC,LZ,000.000" / "INCH,TZ,00.0000": zeros pattern gives the digit format
		parts := strings.Split(line, ",")
		for _, p := range parts[1:] {
			p = strings.TrimSpace(p)
			switch p {
			case "LZ":
				lz = true
			case "TZ":
				lz = false
			}
			if a, b, ok := strings.Cut(p, "."); ok && strings.Trim(a, "0") == "" && strings.Trim(b, "0") == "" && a != "" {
				intD, decD = len(a), len(b)
				fmtFixed = true
			}
		}
	}

	num := func(s string) float64 {
		if strings.Contains(s, ".") {
			v, _ := strconv.ParseFloat(s, 64)
			return v * scale
		}
		neg := strings.HasPrefix(s, "-")
		s = strings.TrimLeft(s, "+-")
		total := intD + decD
		if lz {
			for len(s) < total {
				s += "0"
			}
		} else {
			for len(s) < total {
				s = "0" + s
			}
		}
		iv, _ := strconv.ParseInt(s, 10, 64)
		v := float64(iv) / math.Pow10(decD)
		if neg {
			v = -v
		}
		return v * scale
	}

	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r", ""), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, ";") {
			c := strings.TrimSpace(strings.TrimPrefix(line, ";"))
			if strings.HasPrefix(c, "#@! TF.FileFunction,") {
				L.Function = strings.TrimPrefix(c, "#@! TF.FileFunction,")
			}
			if strings.HasPrefix(c, "#@! TA.AperFunction,") {
				pendingFn = strings.TrimPrefix(c, "#@! TA.AperFunction,")
			}
			// Altium: ;FILE_FORMAT=2:5   ;TYPE=PLATED / NON_PLATED
			if strings.HasPrefix(strings.ToUpper(c), "FILE_FORMAT=") {
				if a, b, ok := strings.Cut(strings.TrimPrefix(strings.ToUpper(c), "FILE_FORMAT="), ":"); ok {
					if v, err := strconv.Atoi(strings.TrimSpace(a)); err == nil {
						intD = v
					}
					if v, err := strconv.Atoi(strings.TrimSpace(b)); err == nil {
						decD = v
					}
					fmtFixed = true
				}
			}
			if u := strings.ToUpper(strings.ReplaceAll(c, " ", "")); strings.HasPrefix(u, "TYPE=") {
				p := u == "TYPE=PLATED"
				typePlated = &p
			}
			if strings.HasPrefix(c, "FORMAT={") {
				// KiCad: FORMAT={-:-/ absolute / metric / decimal} or {3:3/...}
				f := strings.TrimPrefix(c, "FORMAT={")
				if a, b, ok := strings.Cut(strings.SplitN(f, "/", 2)[0], ":"); ok {
					if v, err := strconv.Atoi(strings.TrimSpace(a)); err == nil {
						intD = v
					}
					if v, err := strconv.Atoi(strings.TrimSpace(b)); err == nil {
						decD = v
					}
				}
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "METRIC"):
			scale, L.Units = 1, "mm"
			unitFmt(line)
			continue
		case strings.HasPrefix(line, "INCH"):
			scale, L.Units = 25.4, "inch"
			if !fmtFixed {
				intD, decD = 2, 4
			}
			unitFmt(line)
			continue
		case line == "%" || line == "M95":
			header = false
			continue
		case line == "M30":
			break
		case line == "M15":
			routing = true
			continue
		case line == "M16" || line == "M17":
			routing = false
			continue
		}
		if line[0] == 'T' {
			j := 1
			for j < len(line) && line[j] >= '0' && line[j] <= '9' {
				j++
			}
			tname := "T" + strings.TrimLeft(line[1:j], "0")
			if tname == "T" {
				tname = "T0"
			}
			if ci := strings.Index(line, "C"); ci > 0 {
				d, _ := strconv.ParseFloat(strings.TrimSpace(strings.FieldsFunc(line[ci+1:], func(r rune) bool { return r != '.' && (r < '0' || r > '9') })[0]), 64)
				t := &DrillTool{Name: tname, Diameter: round4(d * scale), Function: pendingFn}
				if _, ok := tools[tname]; !ok {
					order = append(order, tname)
				}
				tools[tname] = t
				pendingFn = ""
				if header {
					continue
				}
			}
			cur = tools[tname]
			continue
		}
		if header {
			continue
		}
		if strings.HasPrefix(line, "G00") || strings.HasPrefix(line, "G01") || strings.HasPrefix(line, "G85") {
			// routed slot moves: count the plunge only
			if strings.HasPrefix(line, "G00") {
				routing = true
			} else {
				continue
			}
			line = line[3:]
		}
		if line[0] == 'X' || line[0] == 'Y' {
			if routing && !strings.HasPrefix(line, "X") {
				continue
			}
			var x, y float64
			s := line
			if xi := strings.Index(s, "X"); xi >= 0 {
				e := strings.IndexAny(s[xi+1:], "YG")
				if e < 0 {
					e = len(s) - xi - 1
				}
				x = num(s[xi+1 : xi+1+e])
			}
			if yi := strings.Index(s, "Y"); yi >= 0 {
				e := strings.IndexAny(s[yi+1:], "XG")
				if e < 0 {
					e = len(s) - yi - 1
				}
				y = num(s[yi+1 : yi+1+e])
			}
			if strings.Contains(s, "G85") { // slot: one hole
				routing = false
			}
			if cur != nil {
				cur.Hits++
				L.Hits++
				r := cur.Diameter / 2
				bb = bb.Add(geom.Pt{X: x - r, Y: y - r}).Add(geom.Pt{X: x + r, Y: y + r})
			}
		}
	}
	for _, n := range order {
		L.Tools = append(L.Tools, *tools[n])
	}
	if !bb.Empty() {
		L.BBox = &BBox{bb.Min.X, bb.Min.Y, bb.Max.X, bb.Max.Y}
	}
	if L.Function != "" {
		p := strings.HasPrefix(L.Function, "Plated")
		L.Plated = &p
	} else if typePlated != nil {
		L.Plated = typePlated
	} else {
		n := strings.ToLower(name)
		if strings.Contains(n, "npth") || strings.Contains(n, "non-plated") || strings.Contains(n, "nonplated") || strings.Contains(n, "non_plated") || strings.Contains(n, "unplated") {
			p := false
			L.Plated = &p
		} else if strings.Contains(n, "pth") || strings.Contains(n, "plated") {
			p := true
			L.Plated = &p
		}
	}
	return L
}

// ---------------- Job ----------------

func ParseJob(data []byte) (*Job, error) {
	var raw struct {
		GeneralSpecs struct {
			ProjectId      struct{ Name string }
			Size           struct{ X, Y float64 }
			LayerNumber    int
			BoardThickness float64
			Finish         string
		}
		DesignRules []struct {
			Layers                                                                          string
			PadToPad, PadToTrack, TrackToTrack, MinLineWidth, TrackToRegion, RegionToRegion float64
		}
		FilesAttributes []struct {
			Path, FileFunction string
		}
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	j := &Job{
		ProjectName: raw.GeneralSpecs.ProjectId.Name, SizeX: raw.GeneralSpecs.Size.X, SizeY: raw.GeneralSpecs.Size.Y,
		LayerNumber: raw.GeneralSpecs.LayerNumber, BoardThickness: raw.GeneralSpecs.BoardThickness, Finish: raw.GeneralSpecs.Finish,
	}
	for _, r := range raw.DesignRules {
		j.Rules = append(j.Rules, JobRule{r.Layers, r.PadToPad, r.PadToTrack, r.TrackToTrack, r.MinLineWidth, r.TrackToRegion, r.RegionToRegion})
	}
	for _, f := range raw.FilesAttributes {
		j.Files = append(j.Files, JobFile{f.Path, f.FileFunction})
	}
	return j, nil
}

// ByKind returns layers with the given kind (and side, if non-empty).
func (p *Package) ByKind(kind, side string) []*Layer {
	var out []*Layer
	for _, l := range p.Layers {
		if l.Kind == kind && (side == "" || l.Side == side) {
			out = append(out, l)
		}
	}
	return out
}

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }

func appendOnce(ss []string, s string) []string {
	for _, x := range ss {
		if x == s {
			return ss
		}
	}
	return append(ss, s)
}
