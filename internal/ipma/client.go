package ipma

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	// UserAgent identifies us to IPMA (CLAUDE.md: be a polite API citizen).
	UserAgent    = "alertas/0.1 (github.com/rodolfonuneslopes/alertas)"
	warningsPath = "/open-data/forecast/warnings/warnings_www.json"
	feedLayout   = "2006-01-02T15:04:05"

	// MaxResponseBytes caps what is read from an IPMA response. The feeds
	// are about 40 KB; a larger body is cut off and then fails to decode,
	// rather than filling memory if something upstream goes wrong.
	MaxResponseBytes = 4 << 20
)

// FeedLocation is the timezone the feed's startTime/endTime are written in.
// The feed carries no offset and IPMA doesn't document it. UTC is assumed
// because IPMA's forecast pages state their times in UTC. UNVERIFIED: check
// against ipma.pt during summer time, when Lisbon is UTC+1 (see PROGRESS.md).
var FeedLocation = time.UTC

// Level is an IPMA awareness level.
type Level string

const (
	Green  Level = "green"
	Yellow Level = "yellow"
	Orange Level = "orange"
	Red    Level = "red"
)

// Rank orders levels by severity; unknown levels rank with green.
func (l Level) Rank() int {
	switch l {
	case Yellow:
		return 1
	case Orange:
		return 2
	case Red:
		return 3
	}
	return 0
}

// Warning is one entry of the IPMA warnings feed, with its area resolved and
// its times parsed.
type Warning struct {
	AreaID   string    `json:"areaId"`
	AreaName string    `json:"areaName"`
	Type     string    `json:"type"`
	Level    Level     `json:"level"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Text     string    `json:"text"`
}

// rawWarning is the feed entry exactly as IPMA sends it.
type rawWarning struct {
	AreaID    string `json:"idAreaAviso"`
	Type      string `json:"awarenessTypeName"`
	Level     string `json:"awarenessLevelID"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Text      string `json:"text"`
}

// Client fetches the current IPMA warnings feed.
type Client interface {
	Warnings(ctx context.Context) ([]Warning, error)
}

type client struct {
	baseURL    string
	httpClient *http.Client
}

// New returns a Client backed by api.ipma.pt (or another base URL serving the
// same paths, e.g. a test server).
func New(baseURL string) Client {
	return &client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *client) Warnings(ctx context.Context) ([]Warning, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+warningsPath, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upstream request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("upstream returned %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return Decode(io.LimitReader(resp.Body, MaxResponseBytes))
}

// Decode parses a warnings feed in IPMA's format.
func Decode(r io.Reader) ([]Warning, error) {
	raw, err := decodeRaw(r)
	if err != nil {
		return nil, err
	}
	return convert(raw), nil
}

func decodeRaw(r io.Reader) ([]rawWarning, error) {
	var raw []rawWarning
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return raw, nil
}

// convert resolves areas and parses times. Entries for areas outside the
// mainland list (Madeira, the Azores) are dropped quietly: the app covers
// mainland Portugal only, and they come in every poll. An entry with
// unparseable times is skipped (and logged) rather than failing the whole
// feed: one bad row shouldn't hide every other warning in the country.
func convert(raw []rawWarning) []Warning {
	out := make([]Warning, 0, len(raw))
	for _, r := range raw {
		a, ok := AreaByID(r.AreaID)
		if !ok {
			continue
		}
		start, err1 := time.ParseInLocation(feedLayout, r.StartTime, FeedLocation)
		end, err2 := time.ParseInLocation(feedLayout, r.EndTime, FeedLocation)
		if err1 != nil || err2 != nil {
			log.Printf("ipma: skipping warning with bad times (area=%q start=%q end=%q)", r.AreaID, r.StartTime, r.EndTime)
			continue
		}
		w := Warning{
			AreaID:   r.AreaID,
			AreaName: a.Name,
			Type:     strings.TrimSpace(r.Type),
			Level:    Level(strings.ToLower(strings.TrimSpace(r.Level))),
			Start:    start,
			End:      end,
			Text:     strings.TrimSpace(r.Text),
		}
		out = append(out, w)
	}
	return out
}
