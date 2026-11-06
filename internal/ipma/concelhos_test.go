package ipma_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

func TestConcelhos_CompleteAndValid(t *testing.T) {
	if len(ipma.Concelhos) != 308 {
		t.Fatalf("want 308 concelhos, got %d", len(ipma.Concelhos))
	}
	slug := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	ids, ines, labels := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range ipma.Concelhos {
		if ids[c.ID] || ines[c.INE] || labels[c.Label] {
			t.Errorf("duplicate concelho %+v", c)
		}
		ids[c.ID], ines[c.INE], labels[c.Label] = true, true, true
		// Telegram deep-link payloads: [A-Za-z0-9_-], at most 64 chars.
		if !slug.MatchString(c.ID) || len(c.ID) > 64 {
			t.Errorf("bad id %q", c.ID)
		}
		if len(c.Areas) == 0 {
			t.Errorf("%s has no warning area", c.Label)
		}
		for _, a := range c.Areas {
			if _, ok := ipma.AreaByID(a); !ok {
				t.Errorf("%s maps to unknown area %q", c.Label, a)
			}
		}
	}
}

func TestConcelhos_EveryAreaHasConcelhos(t *testing.T) {
	used := map[string]int{}
	for _, c := range ipma.Concelhos {
		for _, a := range c.Areas {
			used[a]++
		}
	}
	for _, a := range ipma.Areas {
		if used[a.ID] == 0 {
			t.Errorf("no concelho maps to %s (%s)", a.ID, a.Name)
		}
	}
	// Spot checks against the official counts per region.
	want := map[string]int{"LSB": 16, "VIS": 24, "PTO": 18, "AOR": 7, "ACE": 9, "AOC": 3, "MPS": 1, "MRM": 10}
	for area, n := range want {
		if used[area] != n {
			t.Errorf("%s: %d concelhos, want %d", area, used[area], n)
		}
	}
}

func TestConcelhos_KnownMappings(t *testing.T) {
	cases := map[string][]string{
		"sintra":            {"LSB"},
		"covilha":           {"CBO"},
		"evora":             {"EVR"},
		"funchal":           {"MCS", "MRM"},
		"santana":           {"MCN", "MRM"},
		"machico":           {"MCN", "MCS", "MRM"},
		"porto-santo":       {"MPS"},
		"ponta-delgada":     {"AOR"},
		"horta":             {"ACE"},
		"corvo":             {"AOC"},
		"lagoa-faro":        {"FAR"},
		"lagoa-sao-miguel":  {"AOR"},
		"calheta-madeira":   {"MCS", "MRM"},
		"calheta-sao-jorge": {"ACE"},
	}
	for id, want := range cases {
		c, ok := ipma.ConcelhoByID(id)
		if !ok {
			t.Errorf("%s not found", id)
			continue
		}
		if !slices.Equal(c.Areas, want) {
			t.Errorf("%s: areas %v, want %v", id, c.Areas, want)
		}
	}
}

func TestConcelhos_SharedNamesAreDisambiguated(t *testing.T) {
	c, _ := ipma.ConcelhoByID("lagoa-sao-miguel")
	if c.Name != "Lagoa" || c.Label != "Lagoa (São Miguel)" {
		t.Errorf("got %+v", c)
	}
	c, _ = ipma.ConcelhoByID("albergaria-a-velha")
	if c.Label != "Albergaria-a-Velha" {
		t.Errorf("unique names keep a plain label, got %q", c.Label)
	}
}

func TestFindConcelhos(t *testing.T) {
	labels := func(cs []ipma.Concelho) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Label)
		}
		return out
	}
	cases := []struct {
		q    string
		want []string
	}{
		{"Sintra", []string{"Sintra"}},
		{"evora", []string{"Évora"}}, // accents ignored
		{"  SÃO BRÁS de alportel ", []string{"São Brás de Alportel"}},
		{"lagoa", []string{"Lagoa (Faro)", "Lagoa (São Miguel)"}}, // both exact
		{"lagoa (sao miguel)", []string{"Lagoa (São Miguel)"}},
		{"porto", []string{"Porto"}}, // exact beats Porto de Mós, Porto Santo…
		{"", nil},
		{"xyzzy", nil},
	}
	for _, tc := range cases {
		if got := labels(ipma.FindConcelhos(tc.q)); !slices.Equal(got, tc.want) {
			t.Errorf("FindConcelhos(%q) = %v, want %v", tc.q, got, tc.want)
		}
	}

	// Prefix matches come before substring matches.
	got := labels(ipma.FindConcelhos("vila nova de"))
	if len(got) < 5 || got[0][:12] != "Vila Nova de" {
		t.Errorf("prefix search: %v", got)
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"São Brás de Alportel":     "sao-bras-de-alportel",
		"Freixo de Espada à Cinta": "freixo-de-espada-a-cinta",
		"Lagoa (São Miguel)":       "lagoa-sao-miguel",
		"Albergaria-a-Velha":       "albergaria-a-velha",
	}
	for in, want := range cases {
		if got := ipma.Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
