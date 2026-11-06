package ipma

import "strings"

// Concelho is a mainland Portuguese municipality. IPMA issues warnings per
// district, not per concelho, so each concelho maps to the warning area that
// covers it (Areas is a list so the rest of the code doesn't assume one).
type Concelho struct {
	ID       string   `json:"id"`       // stable slug, used in subscriptions and Telegram deep links
	INE      string   `json:"ine"`      // INE code (DTMM)
	Name     string   `json:"name"`     // official name, e.g. "Lagoa"
	Label    string   `json:"label"`    // display name; unique, as names are
	District string   `json:"district"` // e.g. "Faro"
	Areas    []string `json:"areas"`    // IPMA warning areas covering it
}

// districtAreas maps the INE district prefix (first two digits) to the
// warning area.
var districtAreas = map[string]string{
	"01": "AVR", "02": "BJA", "03": "BRG", "04": "BGC", "05": "CBO", "06": "CBR",
	"07": "EVR", "08": "FAR", "09": "GDA", "10": "LRA", "11": "LSB", "12": "PTG",
	"13": "PTO", "14": "STM", "15": "STB", "16": "VCT", "17": "VRL", "18": "VIS",
}

func areasFor(ine string) []string {
	if a, ok := districtAreas[ine[:2]]; ok {
		return []string{a}
	}
	return nil // caught by the tests: every concelho must map somewhere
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

// Mainland concelho names are unique, so the name is both the label and,
// slugged, the id (the tests check there are no duplicates).
func buildConcelhos() []Concelho {
	out := make([]Concelho, 0, len(concelhoRows))
	for _, r := range concelhoRows {
		ine, name, district := r[0], r[1], r[2]
		out = append(out, Concelho{ID: Slug(name), INE: ine, Name: name, Label: name, District: district, Areas: areasFor(ine)})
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
		return exact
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
