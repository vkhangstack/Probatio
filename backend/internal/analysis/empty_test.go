package analysis

import (
	"encoding/json"
	"strings"
	"testing"
)

// The web UI calls .length and .map on these lists, so none may be null.
func TestReportsWithNothingToShowHaveNoNullLists(t *testing.T) {
	const outline = `(kicad_pcb (version 20240108) (layers (0 "F.Cu" signal) (44 "Edge.Cuts" user))
 (gr_rect (start 0 0) (end 20 10) (layer "Edge.Cuts")))`
	for name, in := range map[string]Input{
		"outline only":  {PCB: []byte(outline), MaxCells: 500},
		"no layer list": {PCB: []byte(strings.Replace(outline, `(layers (0 "F.Cu" signal) (44 "Edge.Cuts" user))`, "", 1)), MaxCells: 500},
		"BOM only":      {BOM: []byte("Designator,Comment\nR1,10k\n")},
	} {
		rep, err := Run(in)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		data, err := json.Marshal(rep)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var v any
		_ = json.Unmarshal(data, &v)
		checkNoNull(t, name, v)
		if rep.Thermal != nil && len(rep.Thermal.Maps) == 0 {
			t.Errorf("%s: thermal result without a map", name)
		}
	}
}

func checkNoNull(t *testing.T, path string, v any) {
	switch v := v.(type) {
	case nil:
		t.Errorf("%s is null", path)
	case map[string]any:
		for k, x := range v {
			if k != "temps" { // null marks cells outside the board
				checkNoNull(t, path+"."+k, x)
			}
		}
	case []any:
		for _, x := range v {
			checkNoNull(t, path+"[]", x)
		}
	}
}

func TestEmptyPCBIsAnError(t *testing.T) {
	_, err := Run(Input{PCB: []byte(`(kicad_pcb (version 20240108))`)})
	if err == nil || !strings.Contains(err.Error(), "board is empty") {
		t.Fatal(err)
	}
}
