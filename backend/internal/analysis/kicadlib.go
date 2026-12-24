package analysis

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"boardcheck/internal/kicad"
)

// An installed KiCad ships symbols for some 20 000 parts. They carry no tables of figures, only a datasheet
// link and a one-line description such as "1A Low Dropout regulator, positive, 3.3V fixed output, SOT-223".
// Probatio recognises regulators with it, reads the rated current of regulators and rectifiers, and offers the link for parts whose
// figures are assumed. parts.json always comes first.

// kicadPart is one symbol of KiCad's libraries.
type kicadPart struct {
	name, url string
	filters   []string // footprint name patterns, upper case
	regulator string   // "linear" or "switching" for step-down regulators
	ratedA    float64  // 0 if the description does not state one clearly
}

type kicadLib map[string][]*kicadPart // by upper-case name, with and without a "_SOT223" suffix

// installedKicad reads the libraries once, at the first simulation. Tests replace it.
var installedKicad = sync.OnceValue(func() kicadLib { return readKicadLib(kicadSymbolDir()) })

func kicadSymbolDir() string {
	dirs := []string{os.Getenv("KICAD_SYMBOL_DIR")}
	var globs []string
	switch runtime.GOOS {
	case "darwin":
		globs = []string{"/Applications/KiCad/KiCad.app/Contents/SharedSupport/symbols"}
		if home, err := os.UserHomeDir(); err == nil {
			globs = append(globs, home+"/Applications/KiCad/KiCad.app/Contents/SharedSupport/symbols")
		}
	case "windows":
		globs = []string{`C:\Program Files\KiCad\*\share\kicad\symbols`}
	default:
		globs = []string{"/usr/share/kicad/symbols", "/usr/local/share/kicad/symbols"}
	}
	for _, g := range globs {
		m, _ := filepath.Glob(g)
		sort.Sort(sort.Reverse(sort.StringSlice(m)))
		dirs = append(dirs, m...)
	}
	for _, d := range dirs {
		if st, err := os.Stat(d); d != "" && err == nil && st.IsDir() {
			return d
		}
	}
	return ""
}

func readKicadLib(dir string) kicadLib {
	lib := kicadLib{}
	if dir == "" {
		return lib
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.kicad_sym"))
	split, _ := filepath.Glob(filepath.Join(dir, "*.kicad_symdir", "*.kicad_sym"))
	files = append(files, split...)
	found := make([][]*kicadPart, len(files))
	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.NumCPU())
	for i, f := range files {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			found[i] = readKicadSymbols(f)
		})
	}
	wg.Wait()
	for _, ps := range found {
		for _, p := range ps {
			n := strings.ToUpper(p.name)
			lib[n] = append(lib[n], p)
			if base, _, ok := strings.Cut(n, "_"); ok && base != "" {
				lib[base] = append(lib[base], p)
			}
		}
	}
	return lib
}

var (
	symRe  = regexp.MustCompile(`^(?:\t|  )\(symbol "((?:[^"\\]|\\.)*)"`)
	propRe = regexp.MustCompile(`^(?:\t\t|    )\(property "(Datasheet|Description|ki_description|ki_fp_filters)" "((?:[^"\\]|\\.)*)"`)
)

func readKicadSymbols(file string) []*kicadPart {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	kind := ""
	switch where := filepath.ToSlash(file); {
	case strings.Contains(where, "/Regulator_Linear."):
		kind = "linear"
	case strings.Contains(where, "/Regulator_Switching."):
		kind = "switching"
	}
	var out []*kicadPart
	var cur *kicadPart
	keep := func() {
		if cur != nil && (cur.url != "" || cur.ratedA > 0) && strings.ContainsAny(strings.ToUpper(cur.name), "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			out = append(out, cur)
		}
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		// Only symbol and property lines matter; the rest is drawing.
		if i := indexNonSpace(line); i > 4 || i < 0 || line[i] != '(' {
			continue
		}
		if m := symRe.FindSubmatch(line); m != nil {
			keep()
			cur = &kicadPart{name: strings.ReplaceAll(string(m[1]), "{slash}", "/")}
			continue
		}
		m := propRe.FindSubmatch(line)
		if m == nil || cur == nil {
			continue
		}
		switch v := string(m[2]); string(m[1]) {
		case "Datasheet":
			if strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://") {
				cur.url = v
			}
		case "ki_fp_filters":
			cur.filters = strings.Fields(strings.ToUpper(v))
		default:
			cur.ratedA = describedAmps(v)
			if ratedKindRe.MatchString(v) && !stepUpRe.MatchString(v) {
				cur.regulator = kind
			}
		}
	}
	keep()
	return out
}

func indexNonSpace(b []byte) int {
	for i, c := range b {
		if c != ' ' && c != '\t' {
			return i
		}
	}
	return -1
}

var (
	ratedKindRe = regexp.MustCompile(`(?i)regulator|\bLDO\b|low.?drop|step.?down|\bbuck\b|rectifier|schottky|(switching|standard) diode`)
	// A boost or inverting converter states its switch current, a dual part one rating per output, and a
	// suppressor its pulse current: none of these is the current the rail may carry.
	stepUpRe   = regexp.MustCompile(`(?i)step.?up|boost|sepic|inverting|flyback|negative`)
	notRatedRe = regexp.MustCompile(`(?i)step.?up|boost|sepic|inverting|flyback|switch current|\bisw\b|controller|dual|triple|quad|multi|split|array|pair|series|bridge|zener|transient|suppress|\btvs\b|\bipp\b`)
	ampsRe     = regexp.MustCompile(`(?:^|[\s,/(~=-])(\d+(?:\.\d+)?)[ -]?(m?A)\b( quiescent)?`)
)

// describedAmps is the rated current a KiCad description states, or 0 if it is not clear.
func describedAmps(desc string) float64 {
	if !ratedKindRe.MatchString(desc) || notRatedRe.MatchString(desc) {
		return 0
	}
	amps := 0.0
	for _, m := range ampsRe.FindAllStringSubmatch(desc, -1) {
		v, _ := strconv.ParseFloat(m[1], 64)
		if m[2] == "mA" {
			v /= 1000
		}
		if m[3] != "" || v <= 0 {
			continue
		}
		if amps > 0 && amps != v {
			return 0
		}
		amps = v
	}
	return amps
}

// find looks a footprint up by the words of its value. The symbol's footprint filter must fit. Symbols that
// disagree on the rating give none.
func (lib kicadLib) find(f *kicad.Footprint) *kicadPart {
	if f == nil || len(lib) == 0 {
		return nil
	}
	fp := strings.ToUpper(f.Lib)
	if _, n, ok := strings.Cut(fp, ":"); ok {
		fp = n
	}
	var found *kicadPart
	for _, w := range valueWords(f) {
		for _, p := range lib[w] {
			fits := len(p.filters) == 0
			for _, g := range p.filters {
				if ok, err := path.Match(g, fp); ok && err == nil {
					fits = true
				}
			}
			switch {
			case !fits || found == p:
			case found == nil:
				c := *p
				found = &c
			default:
				if found.ratedA != p.ratedA {
					found.ratedA = 0
				}
				if found.regulator != p.regulator {
					found.regulator = ""
				}
			}
		}
	}
	return found
}
