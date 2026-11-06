// Command mkmap generates internal/handler/web/map.svg from Natural Earth's
// admin-1 boundaries (public domain). It is a one-off tool, not part of the
// server: run it only to regenerate the map.
//
//	curl -LO https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_10m_admin_1_states_provinces.geojson
//	go run ./tools/mkmap ne_10m_admin_1_states_provinces.geojson internal/handler/web/map.svg
//
// Each clickable shape is one <path> with data-areas listing the IPMA warning
// areas it shows (space-separated). The mainland districts map one-to-one.
// The Azores are split into IPMA's three island groups by longitude. Madeira
// island is a single shape for MCN+MCS+MRM, because those zones aren't
// administrative boundaries and no polygon data exists for them.
//
// The source has only ~4,500 points for Portugal, so the geometry is not
// simplified, just rounded to 0.1 SVG units. Simplifying each district on
// its own would open gaps along shared borders.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
)

type feature struct {
	Properties struct {
		Adm0 string `json:"adm0_a3"`
		ISO  string `json:"iso_3166_2"`
		Name string `json:"name"`
	} `json:"properties"`
	Geometry struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	} `json:"geometry"`
}

type ring [][2]float64
type polygon []ring

// mainland maps ISO 3166-2 district codes to IPMA warning areas.
var mainland = map[string]string{
	"PT-01": "AVR", "PT-02": "BJA", "PT-03": "BRG", "PT-04": "BGC", "PT-05": "CBO",
	"PT-06": "CBR", "PT-07": "EVR", "PT-08": "FAR", "PT-09": "GDA", "PT-10": "LRA",
	"PT-11": "LSB", "PT-12": "PTG", "PT-13": "PTO", "PT-14": "STM", "PT-15": "STB",
	"PT-16": "VCT", "PT-17": "VRL", "PT-18": "VIS",
}

// shape is one clickable unit on the map.
type shape struct {
	id    string // DOM id suffix
	areas string // IPMA area codes, space-separated
	label string // accessible name
	polys []polygon
}

// part is one box of geography inside a frame. Most frames have a single
// part; the Azores have three (one per island group) laid side by side, so
// the ~600 km of ocean between the groups doesn't shrink the islands to
// specks. IPMA's own map does the same.
type part struct {
	minLon, maxLon, minLat, maxLat float64
	ids                            []string // shapes drawn in this part; nil means all
}

// frame places one or more parts into a box of the SVG, all at one scale.
// The projection is equirectangular with x scaled by cos(latitude), which is
// accurate enough over a few degrees.
type frame struct {
	x, y, w, h float64
	label      string // inset caption; empty for the mainland
	parts      []part
}

const width, height = 600.0, 600.0

var (
	frameMainland = frame{x: 305, y: 10, w: 285, h: 580, parts: []part{
		{minLon: -9.55, maxLon: -6.15, minLat: 36.92, maxLat: 42.2},
	}}
	frameAzores = frame{x: 10, y: 10, w: 280, h: 190, label: "Açores", parts: []part{
		{minLon: -31.32, maxLon: -31.02, minLat: 39.33, maxLat: 39.75, ids: []string{"AOC"}},
		{minLon: -28.87, maxLon: -26.98, minLat: 38.35, maxLat: 39.12, ids: []string{"ACE"}},
		{minLon: -25.88, maxLon: -24.98, minLat: 36.9, maxLat: 37.94, ids: []string{"AOR"}},
	}}
	frameMadeira = frame{x: 10, y: 360, w: 280, h: 230, label: "Madeira", parts: []part{
		{minLon: -17.3, maxLon: -16.2, minLat: 32.35, maxLat: 33.15},
	}}
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: mkmap <admin1.geojson> <out.svg>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "mkmap:", err)
		os.Exit(1)
	}
}

func run(in, out string) error {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	var fc struct {
		Features []feature `json:"features"`
	}
	if err := json.NewDecoder(f).Decode(&fc); err != nil {
		return fmt.Errorf("decode %s: %w", in, err)
	}

	var mainShapes []shape
	azores := map[string]*shape{
		"AOC": {id: "AOC", areas: "AOC", label: "Açores – Grupo Ocidental"},
		"ACE": {id: "ACE", areas: "ACE", label: "Açores – Grupo Central"},
		"AOR": {id: "AOR", areas: "AOR", label: "Açores – Grupo Oriental"},
	}
	madeira := &shape{id: "MAD", areas: "MCN MCS MRM", label: "Ilha da Madeira"}
	portoSanto := &shape{id: "MPS", areas: "MPS", label: "Porto Santo"}

	for _, ft := range fc.Features {
		if ft.Properties.Adm0 != "PRT" {
			continue
		}
		polys, err := decodeGeometry(ft.Geometry.Type, ft.Geometry.Coordinates)
		if err != nil {
			return fmt.Errorf("%s: %w", ft.Properties.Name, err)
		}
		switch iso := ft.Properties.ISO; {
		case mainland[iso] != "":
			code := mainland[iso]
			mainShapes = append(mainShapes, shape{id: code, areas: code, label: ft.Properties.Name, polys: polys})
		case iso == "PT-20": // Azores
			for _, p := range polys {
				lon, _ := center(p[0])
				group := "ACE"
				if lon < -30 {
					group = "AOC" // Flores, Corvo
				} else if lon > -26 {
					group = "AOR" // São Miguel, Santa Maria
				}
				azores[group].polys = append(azores[group].polys, p)
			}
		case iso == "PT-30": // Madeira
			for _, p := range polys {
				lon, lat := center(p[0])
				switch {
				case lat < 31:
					// Selvagens: uninhabited, far south, no warning area.
				case lat > 32.95 && lon > -16.5:
					portoSanto.polys = append(portoSanto.polys, p)
				default:
					madeira.polys = append(madeira.polys, p) // includes the Desertas
				}
			}
		default:
			return fmt.Errorf("unexpected Portuguese region %s (%s)", iso, ft.Properties.Name)
		}
	}
	if len(mainShapes) != len(mainland) {
		return fmt.Errorf("found %d mainland districts, want %d", len(mainShapes), len(mainland))
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" class="pt-map">`+"\n", width, height)
	b.WriteString("<!-- Generated by tools/mkmap from Natural Earth admin-1 (public domain). Do not edit by hand. -->\n")
	writeFrame(&b, frameAzores, []*shape{azores["AOC"], azores["ACE"], azores["AOR"]})
	writeFrame(&b, frameMadeira, []*shape{madeira, portoSanto})
	ms := make([]*shape, len(mainShapes))
	for i := range mainShapes {
		ms[i] = &mainShapes[i]
	}
	writeFrame(&b, frameMainland, ms)
	b.WriteString("</svg>\n")

	return os.WriteFile(out, []byte(b.String()), 0o644)
}

func decodeGeometry(typ string, raw json.RawMessage) ([]polygon, error) {
	switch typ {
	case "Polygon":
		var p polygon
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return []polygon{p}, nil
	case "MultiPolygon":
		var ps []polygon
		if err := json.Unmarshal(raw, &ps); err != nil {
			return nil, err
		}
		return ps, nil
	}
	return nil, fmt.Errorf("unsupported geometry %q", typ)
}

func center(r ring) (lon, lat float64) {
	for _, p := range r {
		lon += p[0]
		lat += p[1]
	}
	n := float64(len(r))
	return lon / n, lat / n
}

func writeFrame(b *strings.Builder, f frame, shapes []*shape) {
	const pad, gap = 8.0, 14.0
	top := 0.0
	if f.label != "" {
		top = 20 // room for the caption
	}
	cosOf := func(p part) float64 { return math.Cos((p.minLat + p.maxLat) / 2 * math.Pi / 180) }

	// One scale for the whole frame, fitted to the widest/tallest content.
	var sumX, maxY float64
	for _, p := range f.parts {
		sumX += (p.maxLon - p.minLon) * cosOf(p)
		maxY = math.Max(maxY, p.maxLat-p.minLat)
	}
	gaps := gap * float64(len(f.parts)-1)
	scale := math.Min((f.w-2*pad-gaps)/sumX, (f.h-2*pad-top)/maxY)

	b.WriteString("<g>\n")
	if f.label != "" {
		fmt.Fprintf(b, `<rect class="inset-frame" x="%g" y="%g" width="%g" height="%g" rx="6"/>`+"\n", f.x, f.y, f.w, f.h)
		fmt.Fprintf(b, `<text class="inset-label" x="%g" y="%g">%s</text>`+"\n", f.x+10, f.y+20, f.label)
	}

	// Centre the row of parts horizontally; centre each part vertically.
	x := f.x + (f.w-(sumX*scale+gaps))/2
	for i, p := range f.parts {
		cos := cosOf(p)
		pw, ph := (p.maxLon-p.minLon)*cos*scale, (p.maxLat-p.minLat)*scale
		offX, offY := x, f.y+top+(f.h-top-ph)/2
		project := func(lon, lat float64) (float64, float64) {
			return offX + (lon-p.minLon)*cos*scale, offY + (p.maxLat-lat)*scale
		}
		if i > 0 {
			sx := math.Round((x-gap/2)*10) / 10
			fmt.Fprintf(b, `<line class="inset-sep" x1="%g" y1="%g" x2="%g" y2="%g"/>`+"\n", sx, f.y+top+pad, sx, f.y+f.h-pad)
		}
		for _, s := range shapes {
			if p.ids != nil && !slices.Contains(p.ids, s.id) {
				continue
			}
			fmt.Fprintf(b, `<path id="map-%s" class="area" data-areas="%s" tabindex="0" role="button" aria-label="%s" d="%s"><title>%s</title></path>`+"\n",
				s.id, s.areas, s.label, pathData(s.polys, project), s.label)
		}
		x += pw + gap
	}
	b.WriteString("</g>\n")
}

func pathData(polys []polygon, project func(lon, lat float64) (float64, float64)) string {
	var d strings.Builder
	for _, p := range polys {
		for _, r := range p {
			var lastX, lastY float64
			n := 0
			for i, pt := range r {
				x, y := project(pt[0], pt[1])
				x, y = math.Round(x*10)/10, math.Round(y*10)/10
				if i > 0 && x == lastX && y == lastY {
					continue // collapsed by rounding
				}
				if n == 0 {
					d.WriteString("M")
				} else {
					d.WriteString(" ")
				}
				fmt.Fprintf(&d, "%g,%g", x, y)
				lastX, lastY = x, y
				n++
			}
			d.WriteString("Z")
		}
	}
	return d.String()
}
