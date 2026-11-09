// Package forecast computes the site's own "extra" alerts from IPMA's hourly
// forecast for each concelho. Only low humidity: IPMA has no warning for it,
// while heat and cold are left to IPMA's own Tempo Quente / Tempo Frio
// warnings (district thresholds, 48 h persistence), which the owner's
// thresholds contradicted. The thresholds are the site owner's.
package forecast

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// Measure is what a rule looks at.
type Measure string

const (
	Dry Measure = "humidade" // hourly relative humidity, low
)

// Rule maps a measure to levels. For "below" rules (low humidity) a level is
// reached when the value is at or under its threshold; otherwise at or over.
type Rule struct {
	Measure Measure `json:"measure"`
	Name    string  `json:"name"` // Portuguese display name
	Unit    string  `json:"unit"`
	Below   bool    `json:"below"`
	Yellow  float64 `json:"yellow"`
	Orange  float64 `json:"orange"`
	Red     float64 `json:"red"`
}

// DefaultRules are the owner's thresholds (decided 2026-11-06; heat and
// cold dropped 2026-11-09).
var DefaultRules = []Rule{
	{Measure: Dry, Name: "Humidade baixa", Unit: "%", Below: true, Yellow: 40, Orange: 30, Red: 20},
}

// Level returns the level value v reaches, or ipma.Green for none.
func (r Rule) Level(v float64) ipma.Level {
	reaches := func(t float64) bool {
		if r.Below {
			return v <= t
		}
		return v >= t
	}
	switch {
	case reaches(r.Red):
		return ipma.Red
	case reaches(r.Orange):
		return ipma.Orange
	case reaches(r.Yellow):
		return ipma.Yellow
	}
	return ipma.Green
}

// worse reports whether a is a more extreme value than b for this rule.
func (r Rule) worse(a, b float64) bool {
	if r.Below {
		return a < b
	}
	return a > b
}

func (r Rule) validate() error {
	switch r.Measure {
	case Dry:
	default:
		// "calor" and "frio" were removed on purpose: IPMA warns about them.
		return fmt.Errorf("unknown measure %q", r.Measure)
	}
	if r.Name == "" {
		return fmt.Errorf("%s: missing name", r.Measure)
	}
	// Thresholds must get stricter from yellow to red.
	ok := r.Yellow < r.Orange && r.Orange < r.Red
	if r.Below {
		ok = r.Yellow > r.Orange && r.Orange > r.Red
	}
	if !ok {
		return fmt.Errorf("%s: thresholds must get stricter from yellow to orange to red", r.Measure)
	}
	return nil
}

// LoadRules reads rules from a JSON file (an array of Rule) and checks
// them, so thresholds can change without a new release (e.g. from a k8s
// ConfigMap).
func LoadRules(path string) ([]Rule, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read rules: %w", err)
	}
	var rules []Rule
	if err := json.Unmarshal(b, &rules); err != nil {
		return nil, fmt.Errorf("parse rules %s: %w", path, err)
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("rules %s: no rules", path)
	}
	seen := map[Measure]bool{}
	for _, r := range rules {
		if err := r.validate(); err != nil {
			return nil, fmt.Errorf("rules %s: %w", path, err)
		}
		if seen[r.Measure] {
			return nil, fmt.Errorf("rules %s: %s appears twice", path, r.Measure)
		}
		seen[r.Measure] = true
	}
	return rules, nil
}
