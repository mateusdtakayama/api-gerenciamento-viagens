package kernel

import (
	"errors"
	"fmt"
	"time"
)

var ErrEmptyInterval = errors.New("kernel: arrival must be after departure")

// Interval é o período de uma viagem, semiaberto: [Departure, Arrival). Uma
// chegada às 10:00 e uma partida às 10:00 não se sobrepõem.
type Interval struct {
	Departure, Arrival time.Time
}

// NewInterval recusa intervalo vazio ou invertido.
func NewInterval(departure, arrival time.Time) (Interval, error) {
	if !arrival.After(departure) {
		return Interval{}, fmt.Errorf("%w: %s → %s", ErrEmptyInterval, departure, arrival)
	}
	return Interval{Departure: departure, Arrival: arrival}, nil
}

func (a Interval) Overlaps(b Interval) bool {
	return a.Departure.Before(b.Arrival) && b.Departure.Before(a.Arrival)
}

// Gap é o tempo entre os dois intervalos, de qualquer lado. Supõe que eles não
// se sobrepõem.
func (a Interval) Gap(b Interval) time.Duration {
	if !b.Arrival.After(a.Departure) {
		return a.Departure.Sub(b.Arrival)
	}
	return b.Departure.Sub(a.Arrival)
}
