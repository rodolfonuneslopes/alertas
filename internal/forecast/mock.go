package forecast

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// MockClient serves one sample forecast file (IPMA's aggregate format) for
// every location, shifted so it starts at Base, and with values pushed past
// the thresholds for some locations so the extra alerts have something to
// show. Enabled with IPMA_MOCK=true.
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
		// Location IDs end in a two-digit suffix that is usually 00, so
		// mix in the concelho digits to spread the variations around.
		switch (locationID / 100) % 8 {
		case 0: // heat wave
			p.Temp += 21
			p.Humidity *= 0.3
		case 1: // cold snap
			p.Temp -= 12
		case 2: // dry air
			p.Humidity *= 0.35
		}
		out[i] = p
	}
	return out, nil
}
