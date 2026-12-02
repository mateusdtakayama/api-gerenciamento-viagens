package kernel

import (
	"errors"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func iv(dep, arr time.Duration) Interval {
	return Interval{Departure: base.Add(dep), Arrival: base.Add(arr)}
}

func TestNewInterval(t *testing.T) {
	if _, err := NewInterval(base, base.Add(time.Nanosecond)); err != nil {
		t.Errorf("1ns: err = %v, want nil", err)
	}
	for name, arr := range map[string]time.Time{"igual": base, "invertido": base.Add(-time.Minute)} {
		if _, err := NewInterval(base, arr); !errors.Is(err, ErrEmptyInterval) {
			t.Errorf("%s: err = %v, want ErrEmptyInterval", name, err)
		}
	}
}

func TestOverlaps(t *testing.T) {
	h := time.Hour
	a := iv(0, 4*h)
	cases := []struct {
		name string
		b    Interval
		want bool
	}{
		{"idêntico", iv(0, 4*h), true},
		{"contido", iv(1*h, 3*h), true},
		{"contém", iv(-1*h, 5*h), true},
		{"parcial à esquerda", iv(-2*h, 1*h), true},
		{"parcial à direita", iv(3*h, 6*h), true},
		{"encostado antes (semiaberto)", iv(-4*h, 0), false},
		{"encostado depois (semiaberto)", iv(4*h, 8*h), false},
		{"1ns de sobreposição", iv(4*h-time.Nanosecond, 8*h), true},
		{"longe", iv(10*h, 12*h), false},
	}
	for _, tc := range cases {
		if got := a.Overlaps(tc.b); got != tc.want {
			t.Errorf("%s: Overlaps = %v, want %v", tc.name, got, tc.want)
		}
		if got := tc.b.Overlaps(a); got != tc.want {
			t.Errorf("%s: Overlaps não é simétrico", tc.name)
		}
	}
}

func TestGap(t *testing.T) {
	h := time.Hour
	a := iv(0, 4*h)
	cases := []struct {
		name string
		b    Interval
		want time.Duration
	}{
		{"antes, encostado", iv(-4*h, 0), 0},
		{"depois, encostado", iv(4*h, 8*h), 0},
		{"antes, 8h", iv(-12*h, -8*h), 8 * h},
		{"depois, 8h", iv(12*h, 20*h), 8 * h},
		{"depois, 7h59", iv(4*h+7*h+59*time.Minute, 20*h), 7*h + 59*time.Minute},
	}
	for _, tc := range cases {
		if got := a.Gap(tc.b); got != tc.want {
			t.Errorf("%s: Gap = %v, want %v", tc.name, got, tc.want)
		}
		if got := tc.b.Gap(a); got != tc.want {
			t.Errorf("%s: Gap não é simétrico: %v", tc.name, got)
		}
	}
}
