package ipma

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// MockClient serves warnings from a local file in IPMA's feed format, re-read
// on every call so you can edit it while the server runs (e.g. add an orange
// warning to trigger a notification). Enabled via IPMA_MOCK=true.
//
// Besides IPMA's absolute times, startTime/endTime may be relative:
// "now", "now+3h", "now-30m" (any time.ParseDuration value). That keeps the
// sample file useful without editing dates. They are resolved against Base,
// not the current time, so a warning keeps the same start time on every
// poll; otherwise the notifier would see it as a new warning each time.
type MockClient struct {
	Path string
	Base time.Time // "now" in the file; zero means the time of each call
}

func (m MockClient) Warnings(ctx context.Context) ([]Warning, error) {
	f, err := os.Open(m.Path)
	if err != nil {
		return nil, fmt.Errorf("open mock file: %w", err)
	}
	defer f.Close()

	raw, err := decodeRaw(f)
	if err != nil {
		return nil, err
	}

	base := m.Base
	if base.IsZero() {
		base = time.Now()
	}
	t := base.In(FeedLocation).Truncate(time.Minute)
	for i := range raw {
		raw[i].StartTime = resolveRelative(raw[i].StartTime, t)
		raw[i].EndTime = resolveRelative(raw[i].EndTime, t)
	}
	return convert(raw), nil
}

// resolveRelative turns "now±<duration>" into an absolute feed timestamp and
// leaves anything else untouched.
func resolveRelative(s string, now time.Time) string {
	rest, ok := strings.CutPrefix(s, "now")
	if !ok {
		return s
	}
	var d time.Duration
	if rest != "" {
		var err error
		if d, err = time.ParseDuration(rest); err != nil {
			return s // left as-is; convert() will log and skip it
		}
	}
	return now.Add(d).Format(feedLayout)
}
