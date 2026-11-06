package ipma

import (
	"slices"
	"strings"
)

// Concelho is a Portuguese municipality. IPMA issues warnings per district
// or island group, not per concelho, so each concelho maps to the warning
// area(s) that cover it.
type Concelho struct {
	ID       string   `json:"id"`       // stable slug, used in subscriptions and Telegram deep links
	INE      string   `json:"ine"`      // INE code (DTMM)
	Name     string   `json:"name"`     // official name, e.g. "Lagoa"
	Label    string   `json:"label"`    // unique display name, e.g. "Lagoa (São Miguel)"
	District string   `json:"district"` // district (mainland) or island
	Region   Region   `json:"region"`
	Areas    []string `json:"areas"` // IPMA warning areas covering it
}

// districtAreas maps the INE district prefix (first two digits) to the
// warning area, for the mainland and the island prefixes that map to one
// area. Madeira island (31) is handled separately because its concelhos
// span several zones.
var districtAreas = map[string]string{
	"01": "AVR", "02": "BJA", "03": "BRG", "04": "BGC", "05": "CBO", "06": "CBR",
	"07": "EVR", "08": "FAR", "09": "GDA", "10": "LRA", "11": "LSB", "12": "PTG",
	"13": "PTO", "14": "STM", "15": "STB", "16": "VCT", "17": "VRL", "18": "VIS",
	"32": "MPS", // Porto Santo
	"41": "AOR", // Santa Maria
	"42": "AOR", // São Miguel
	"43": "ACE", // Terceira
	"44": "ACE", // Graciosa
	"45": "ACE", // São Jorge
	"46": "ACE", // Pico
	"47": "ACE", // Faial
	"48": "AOC", // Flores
	"49": "AOC", // Corvo
}

// Madeira island's warning zones (north coast, south coast, mountains) have
// no published boundaries. The mountains (MRM) reach into almost every
// concelho, so all of them get MRM plus the coast(s) they face. Machico
// faces both: its Porto da Cruz parish is on the north coast.
var madeiraCoasts = map[string][]string{
	"3106": {"MCN"},        // Porto Moniz
	"3109": {"MCN"},        // Santana
	"3110": {"MCN"},        // São Vicente
	"3104": {"MCN", "MCS"}, // Machico
	// Every other Madeira concelho faces south.
}

func areasFor(ine string) []string {
	prefix := ine[:2]
	if prefix == "31" {
		coasts, ok := madeiraCoasts[ine]
		if !ok {
			coasts = []string{"MCS"}
		}
		return append(slices.Clone(coasts), "MRM")
	}
	if a, ok := districtAreas[prefix]; ok {
		return []string{a}
	}
	return nil // caught by the tests: every concelho must map somewhere
}

func regionFor(ine string) Region {
	switch ine[0] {
	case '3':
		return Madeira
	case '4':
		return Acores
	}
	return Continente
}

// Concelhos is the full list, in the source's order (by INE code).
var Concelhos = buildConcelhos()

var concelhoByID = func() map[string]Concelho {
	m := make(map[string]Concelho, len(Concelhos))
	for _, c := range Concelhos {
		m[c.ID] = c
	}
	return m
}()

func buildConcelhos() []Concelho {
	// Names shared by two concelhos (Calheta, Lagoa) get the district or
	// island in their label and id, so both stay unique.
	count := map[string]int{}
	for _, r := range concelhoRows {
		count[r[1]]++
	}
	out := make([]Concelho, 0, len(concelhoRows))
	for _, r := range concelhoRows {
		ine, name, district := r[0], r[1], r[2]
		c := Concelho{ID: Slug(name), INE: ine, Name: name, Label: name, District: district, Region: regionFor(ine), Areas: areasFor(ine)}
		if count[name] > 1 {
			c.ID = Slug(name + " " + district)
			c.Label = name + " (" + district + ")"
		}
		out = append(out, c)
	}
	return out
}

// ConcelhoByID looks up a concelho by its slug.
func ConcelhoByID(id string) (Concelho, bool) {
	c, ok := concelhoByID[id]
	return c, ok
}

// FindConcelhos searches by name, ignoring case and accents ("evora" finds
// Évora). An exact match wins outright; otherwise prefix matches come before
// substring matches.
func FindConcelhos(query string) []Concelho {
	q := Fold(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var exact, prefix, contains []Concelho
	for _, c := range Concelhos {
		name, label := Fold(c.Name), Fold(c.Label)
		switch {
		case name == q || label == q || c.ID == q:
			exact = append(exact, c)
		case strings.HasPrefix(name, q):
			prefix = append(prefix, c)
		case strings.Contains(name, q):
			contains = append(contains, c)
		}
	}
	if len(exact) > 0 {
		return exact // both Lagoas for "lagoa", so the user can pick
	}
	return append(prefix, contains...)
}

var foldReplacer = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i",
	"ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c",
)

// Fold lowercases and strips Portuguese diacritics, for matching.
func Fold(s string) string {
	return foldReplacer.Replace(strings.ToLower(s))
}

// Slug turns a name into an id: "São Brás de Alportel" → "sao-bras-de-alportel".
// The result only uses [a-z0-9-], which Telegram deep links accept.
func Slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range Fold(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}
