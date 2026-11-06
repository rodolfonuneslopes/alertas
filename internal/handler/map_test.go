package handler

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// TestMapCoversEveryArea guards the generated map.svg: every IPMA warning
// area must be on the map (or a warning could go uncoloured), and every shape
// must point at real areas.
func TestMapCoversEveryArea(t *testing.T) {
	b, err := webFS.ReadFile("web/map.svg")
	if err != nil {
		t.Fatal(err)
	}

	covered := map[string]bool{}
	ids := map[string]bool{}
	dec := xml.NewDecoder(strings.NewReader(string(b)))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "path" {
			continue
		}
		var id, areas string
		for _, a := range el.Attr {
			switch a.Name.Local {
			case "id":
				id = a.Value
			case "data-areas":
				areas = a.Value
			}
		}
		if ids[id] {
			t.Errorf("duplicate shape id %q", id)
		}
		ids[id] = true
		for _, code := range strings.Fields(areas) {
			if _, ok := ipma.AreaByID(code); !ok {
				t.Errorf("shape %s refers to unknown area %q", id, code)
			}
			if covered[code] {
				t.Errorf("area %s is on more than one shape", code)
			}
			covered[code] = true
		}
	}

	for _, a := range ipma.Areas {
		if !covered[a.ID] {
			t.Errorf("area %s (%s) is missing from map.svg", a.ID, a.Name)
		}
	}
}
