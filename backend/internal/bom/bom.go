// Package bom parses BOM CSV files (KiCad, JLCPCB, generic) and parses component values.
package bom

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Line is one BOM row expanded to a single reference designator.
type Line struct {
	Ref       string `json:"ref"`
	Value     string `json:"value"`
	Footprint string `json:"footprint,omitempty"`
	MPN       string `json:"mpn,omitempty"`
	LCSC      string `json:"lcsc,omitempty"`
	DNP       bool   `json:"dnp,omitempty"`
	Row       int    `json:"row"`
}

// BOM is a parsed bill of materials.
type BOM struct {
	Lines    []Line   `json:"lines"`
	Columns  []string `json:"columns"`
	Warnings []string `json:"warnings,omitempty"`
}

// ByRef indexes lines by reference.
func (b *BOM) ByRef() map[string]Line {
	m := map[string]Line{}
	for _, l := range b.Lines {
		m[l.Ref] = l
	}
	return m
}

var (
	colRef = []string{"reference", "references", "refs", "designator", "designators", "ref", "refdes", "ref des", "ref. des.", "reference designator", "part reference", "parts", "components"}
	// Value: KiCad "Value"; Altium "Comment"; EasyEDA "Name"/"Value"
	colVal  = []string{"value", "val", "comment", "name", "part", "description"}
	colFp   = []string{"footprint", "package", "pattern", "case", "footprint name"}
	colMPN  = []string{"mpn", "manufacturer part number", "manufacturer part", "manufacturer part number 1", "mfr part", "mfr. part #", "mfr part number", "part number", "manufacturer_part_number", "mfr_pn", "mfg part #"}
	colLCSC = []string{"lcsc", "lcsc part", "lcsc part #", "lcsc part number", "lcsc#", "jlcpcb part #", "jlcpcb part", "supplier part", "supplier part number 1", "c number"}
	colDNP  = []string{"dnp", "do not populate", "do not place", "exclude from bom"}
	colQty  = []string{"qty", "quantity"}
)

// Parse parses CSV/TSV/semicolon BOM data.
func Parse(data []byte) (*BOM, error) {
	data = decodeText(data)
	delim := detectDelim(data)
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("bom csv: %w", err)
	}
	// header = first row that has a reference-ish column
	hdr := -1
	for i, row := range rows {
		if i > 20 {
			break
		}
		if findCol(row, colRef) >= 0 {
			hdr = i
			break
		}
	}
	iRefGuess := -1
	if hdr < 0 {
		// No known header name: pick the column whose cells look like designators (R1, C3-C5, U2).
		if len(rows) > 1 {
			for c := range rows[0] {
				ok, n := 0, 0
				for _, row := range rows[1:min(len(rows), 30)] {
					if c >= len(row) || strings.TrimSpace(row[c]) == "" {
						continue
					}
					n++
					if refCellRe.MatchString(strings.TrimSpace(row[c])) {
						ok++
					}
				}
				if n > 0 && ok*10 >= n*8 {
					hdr, iRefGuess = 0, c
					break
				}
			}
		}
		if hdr < 0 {
			var cols []string
			if len(rows) > 0 {
				cols = rows[0]
			}
			return nil, fmt.Errorf("bom: no reference/designator column found (columns: %s); expected one named Reference, Refs or Designator", strings.Join(cols, ", "))
		}
	}
	h := rows[hdr]
	b := &BOM{Columns: h}
	iRef, iVal, iFp := findCol(h, colRef), findCol(h, colVal), findCol(h, colFp)
	if iRefGuess >= 0 {
		iRef = iRefGuess
	}
	iMPN, iLCSC, iDNP, iQty := findCol(h, colMPN), findCol(h, colLCSC), findCol(h, colDNP), findCol(h, colQty)
	if iVal >= 0 && strings.EqualFold(strings.TrimSpace(h[iVal]), "description") {
		if v := findExact(h, "value"); v >= 0 {
			iVal = v
		}
	}
	get := func(row []string, i int) string {
		if i < 0 || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}
	for ri, row := range rows[hdr+1:] {
		refs := ExpandRefs(get(row, iRef))
		if len(refs) == 0 {
			continue
		}
		if q := get(row, iQty); q != "" {
			if n, err := strconv.Atoi(q); err == nil && n != len(refs) {
				b.Warnings = append(b.Warnings, fmt.Sprintf("row %d: quantity %d but %d designators (%s)", hdr+ri+2, n, len(refs), get(row, iRef)))
			}
		}
		dnpCell := strings.ToLower(get(row, iDNP))
		dnp := dnpCell != "" && dnpCell != "no" && dnpCell != "0" && dnpCell != "false" && !strings.HasPrefix(dnpCell, "${")
		val := get(row, iVal)
		if strings.EqualFold(val, "DNP") || strings.EqualFold(val, "NC") {
			dnp = true
		}
		for _, ref := range refs {
			b.Lines = append(b.Lines, Line{Ref: ref, Value: val, Footprint: get(row, iFp), MPN: get(row, iMPN), LCSC: get(row, iLCSC), DNP: dnp, Row: hdr + ri + 2})
		}
	}
	// duplicates
	seen := map[string]int{}
	for _, l := range b.Lines {
		seen[l.Ref]++
	}
	var dups []string
	for r, n := range seen {
		if n > 1 {
			dups = append(dups, r)
		}
	}
	sort.Strings(dups)
	for _, d := range dups {
		b.Warnings = append(b.Warnings, "designator listed more than once: "+d)
	}
	return b, nil
}

// decodeText returns UTF-8 text: EasyEDA exports BOMs as UTF-16LE with a BOM mark,
// Excel "Unicode text" is UTF-16 too.
func decodeText(b []byte) []byte {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return b[3:]
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		return utf16To8(b[2:], false)
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		return utf16To8(b[2:], true)
	case len(b) >= 4 && b[1] == 0 && b[3] == 0 && b[0] != 0: // UTF-16LE without mark
		return utf16To8(b, false)
	}
	return b
}

func utf16To8(b []byte, be bool) []byte {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if be {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return []byte(string(utf16.Decode(u)))
}

func detectDelim(data []byte) rune {
	first := string(data[:min(len(data), 2048)])
	if i := strings.IndexByte(first, '\n'); i > 0 {
		first = first[:i]
	}
	best, bc := ',', strings.Count(first, ",")
	for _, d := range []rune{';', '\t'} {
		if c := strings.Count(first, string(d)); c > bc {
			best, bc = d, c
		}
	}
	return best
}

func norm(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), "\"'#:"))
}

func findCol(h []string, names []string) int {
	for _, n := range names {
		for i, c := range h {
			if norm(c) == n {
				return i
			}
		}
	}
	return -1
}

func findExact(h []string, name string) int {
	for i, c := range h {
		if norm(c) == name {
			return i
		}
	}
	return -1
}

var refCellRe = regexp.MustCompile(`^[A-Za-z_]+\d+(\s*[-,;\s]\s*[A-Za-z_]*\d+)*$`)

var rangeRe = regexp.MustCompile(`^([A-Za-z_]+)(\d+)\s*-\s*(?:([A-Za-z_]+))?(\d+)$`)

// ExpandRefs turns "R1, R2 R5-R7" into [R1 R2 R5 R6 R7].
func ExpandRefs(s string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if m := rangeRe.FindStringSubmatch(tok); m != nil && (m[3] == "" || m[3] == m[1]) {
			a, _ := strconv.Atoi(m[2])
			z, _ := strconv.Atoi(m[4])
			if z >= a && z-a < 500 {
				for i := a; i <= z; i++ {
					out = append(out, m[1]+strconv.Itoa(i))
				}
				continue
			}
		}
		out = append(out, tok)
	}
	return out
}

// Prefix returns the alphabetic prefix of a reference (R12 -> R).
func Prefix(ref string) string {
	i := 0
	for i < len(ref) && (unicode.IsLetter(rune(ref[i])) || ref[i] == '_') {
		i++
	}
	return strings.ToUpper(ref[:i])
}

// Value is a parsed component value.
type Value struct {
	Base    float64 // ohms, farads, henries, or 0 if unknown
	Unit    string  // "ohm", "F", "H", ""
	VRating float64 // voltage rating if present ("16V")
	Text    string
}

var (
	vRatingRe = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*V\b`)
	numRe     = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)\s*([pnuµμmkKMGR]?)(\d*)\s*(ohm|Ω|r|f|h)?`)
)

// ParseValue parses "4k7", "10uF 16V", "100nF", "0R", "2.2uH", "5.1k".
func ParseValue(prefix, s string) Value {
	v := Value{Text: s}
	if m := vRatingRe.FindStringSubmatch(s); m != nil {
		v.VRating, _ = strconv.ParseFloat(m[1], 64)
	}
	t := strings.TrimSpace(s)
	if f := strings.Fields(t); len(f) > 0 {
		t = f[0]
	}
	m := numRe.FindStringSubmatch(t)
	if m == nil {
		return v
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	mult := map[string]float64{"p": 1e-12, "n": 1e-9, "u": 1e-6, "µ": 1e-6, "μ": 1e-6, "m": 1e-3, "k": 1e3, "K": 1e3, "M": 1e6, "G": 1e9, "R": 1, "": 1}[m[2]]
	if m[3] != "" { // 4k7 style
		frac, _ := strconv.ParseFloat("0."+m[3], 64)
		n += frac
	}
	n *= mult
	unit := strings.ToLower(m[4])
	switch {
	case prefix == "R" || unit == "ohm" || unit == "Ω" || unit == "r":
		v.Unit = "ohm"
	case prefix == "C" || unit == "f":
		v.Unit = "F"
		if m[2] == "" && unit == "" && n >= 1 { // bare "100" on a cap is probably pF code; leave unknown
			return v
		}
	case prefix == "L" || prefix == "FB" || unit == "h":
		v.Unit = "H"
	default:
		return v
	}
	v.Base = n
	if math.IsNaN(n) {
		v.Base = 0
	}
	return v
}

// FootprintSize extracts the imperial chip size ("0402", "0603", "0805", "1206") from a footprint name.
func FootprintSize(fp string) string {
	for _, s := range []string{"01005", "0201", "0402", "0603", "0805", "1206", "1210", "1812", "2010", "2512"} {
		if strings.Contains(fp, "_"+s+"_") || strings.HasSuffix(fp, "_"+s) || strings.Contains(fp, " "+s) || fp == s {
			return s
		}
	}
	return ""
}

// ResistorPowerRating returns the typical rating (W) of a chip resistor size.
func ResistorPowerRating(size string) float64 {
	return map[string]float64{"01005": 0.031, "0201": 0.05, "0402": 0.063, "0603": 0.1, "0805": 0.125, "1206": 0.25, "1210": 0.5, "1812": 0.75, "2010": 0.75, "2512": 1}[size]
}
