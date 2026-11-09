package forecast

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// MockClient serves one sample forecast file (IPMA's aggregate format) for
// every location, shifted so it starts at Base, with the humidity lowered in
// a few districts so low-humidity alerts of every level show up. Enabled
// with IPMA_MOCK=true.
type MockClient struct {
	Path string
	Base time.Time // "now"; the sample's first hour is moved to Base's hour

	once   sync.Once
	points []Point
	err    error
}

func (m *MockClient) Forecast(ctx context.Context, locationID int) ([]Point, error) {
	m.once.Do(func() {
		f, err := os.Open(m.Path)
		if err != nil {
			m.err = fmt.Errorf("open mock forecast: %w", err)
			return
		}
		defer f.Close()
		m.points, m.err = Decode(f)
		if m.err == nil && len(m.points) == 0 {
			m.err = fmt.Errorf("mock forecast %s has no hourly rows", m.Path)
		}
	})
	if m.err != nil {
		return nil, m.err
	}
	shift := m.Base.Truncate(time.Hour).Sub(m.points[0].Time)
	out := make([]Point, len(m.points))
	for i, p := range m.points {
		p.Time = p.Time.Add(shift)
		p.Humidity *= mockDryness(locationID)
		out[i] = p
	}
	return out, nil
}

// mockDryness scales a location's humidity. Mainland location IDs read
// 1DDCC00 (district DD, concelho CC). The sample's driest hour is 53 %, so:
// Beja reaches red (≤ 20 %), Évora orange, Faro and Setúbal yellow, and
// Santarém only in its even-numbered concelhos; elsewhere nothing. A small
// per-concelho step makes the values differ within a district.
func mockDryness(locationID int) float64 {
	district, concelho := locationID/10000%100, locationID/100%100
	step := 0.02 * float64(concelho%5)
	switch district {
	case 2: // Beja
		return 0.33 + step
	case 7: // Évora
		return 0.48 + step
	case 8, 15: // Faro, Setúbal
		return 0.66 + step
	case 14: // Santarém
		if concelho%2 == 0 {
			return 0.5 + step
		}
	}
	return 1
}
