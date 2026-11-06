package forecast

import "github.com/rodolfonuneslopes/alertas/internal/ipma"

// Location is an IPMA forecast point (globalIdLocal).
type Location struct {
	ID   int
	Name string
}

// LocationFor returns the forecast point used for a concelho: its seat
// where IPMA has one, otherwise the nearest point on the same island.
func LocationFor(c ipma.Concelho) (Location, bool) {
	l, ok := locationRows[c.INE]
	return l, ok
}
