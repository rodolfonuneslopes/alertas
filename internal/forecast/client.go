package forecast

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // the distroless image may lack a zoneinfo database

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// aggregatePath is IPMA's per-location forecast, the one ipma.pt's own
// pages load. It is UNDOCUMENTED (outside /open-data): if it changes shape,
// decoding fails loudly and the extra alerts stop; IPMA warnings carry on.
const aggregatePath = "/public-data/forecast/aggregate/%d.json"

// Client fetches one location's hourly forecast.
type Client interface {
	Forecast(ctx context.Context, locationID int) ([]Point, error)
}

// HTTPClient is the real Client. It remembers each file's ETag and
// Last-Modified and asks IPMA to answer "not modified" when nothing
// changed, which is most of the time.
type HTTPClient struct {
	baseURL    string
	httpClient *http.Client

	mu    sync.Mutex
	cache map[int]cached
}

type cached struct {
	etag, lastModified string
	points             []Point
}

// NewHTTPClient returns a Client for api.ipma.pt (or a test server).
func NewHTTPClient(baseURL string) *HTTPClient {
	return &HTTPClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 15 * time.Second},
		cache:      map[int]cached{},
	}
}

// Forecast returns the hourly points for a location.
func (c *HTTPClient) Forecast(ctx context.Context, locationID int) ([]Point, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+fmt.Sprintf(aggregatePath, locationID), nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", ipma.UserAgent)
	req.Header.Set("Accept", "application/json")
	c.mu.Lock()
	prev, havePrev := c.cache[locationID]
	c.mu.Unlock()
	if havePrev {
		if prev.etag != "" {
			req.Header.Set("If-None-Match", prev.etag)
		}
		if prev.lastModified != "" {
			req.Header.Set("If-Modified-Since", prev.lastModified)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("location %d: %w", locationID, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified && havePrev:
		return prev.points, nil
	case resp.StatusCode != http.StatusOK:
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("location %d: upstream returned %d: %s", locationID, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	points, err := Decode(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("location %d: %w", locationID, err)
	}
	c.mu.Lock()
	c.cache[locationID] = cached{etag: resp.Header.Get("ETag"), lastModified: resp.Header.Get("Last-Modified"), points: points}
	c.mu.Unlock()
	return points, nil
}

// rawPoint is one row of the aggregate file. Numbers come as strings
// ("12.3"), so they're decoded leniently.
type rawPoint struct {
	Period   int     `json:"idPeriodo"`
	Time     string  `json:"dataPrev"`
	Temp     *number `json:"tMed"`
	Humidity *number `json:"hR"`
}

// float returns the value, or NaN when the field was absent.
func (n *number) float() float64 {
	if n == nil {
		return math.NaN()
	}
	return float64(*n)
}

// number accepts "12.3", 12.3 or nothing; IPMA's -99 means "no value".
type number float64

func (n *number) UnmarshalJSON(b []byte) error {
	s := string(bytes.Trim(b, `"`))
	if s == "" || s == "null" {
		*n = number(math.NaN())
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("bad number %s", b)
	}
	if v <= -99 {
		v = math.NaN()
	}
	*n = number(v)
	return nil
}

// hourly is the aggregate file's idPeriodo for hourly rows (~3 days). The
// 3-hourly (3) and daily (24) rows further ahead are ignored: forecasts that
// far out change too much to alert on.
const hourly = 1

// Decode parses an aggregate forecast file into hourly points, oldest first.
func Decode(r io.Reader) ([]Point, error) {
	var raw []rawPoint
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode forecast: %w", err)
	}
	var out []Point
	for _, p := range raw {
		if p.Period != hourly {
			continue
		}
		// Same unverified timezone assumption as the warnings feed.
		t, err := time.ParseInLocation("2006-01-02T15:04:05", p.Time, ipma.FeedLocation)
		if err != nil {
			continue
		}
		out = append(out, Point{Time: t, Temp: p.Temp.float(), Humidity: p.Humidity.float()})
	}
	if len(raw) > 0 && len(out) == 0 {
		return nil, fmt.Errorf("decode forecast: no hourly rows in %d", len(raw))
	}
	return out, nil
}
