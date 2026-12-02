package domain

import (
	"errors"
	"fmt"
	"time"
)

const dateLayout = "2006-01-02"

var ErrInvalidDate = errors.New("schedule: invalid date")

// ParseDate devolve a data como meia-noite em UTC; o fuso só carrega a data.
func ParseDate(s string) (time.Time, error) {
	d, err := time.Parse(dateLayout, s)
	// Reformatar e comparar garante o formato exato, sem depender das tolerâncias de time.Parse.
	if err != nil || d.Format(dateLayout) != s {
		return time.Time{}, fmt.Errorf("%w: %q", ErrInvalidDate, s)
	}
	y, m, day := d.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, time.UTC), nil
}
