// Package clock abstrai a hora atual para permitir testes determinísticos.
package clock

import "time"

type Clock interface {
	Now() time.Time
}

type System struct{}

func (System) Now() time.Time { return time.Now().UTC() }

type fixed time.Time

func Fixed(t time.Time) Clock { return fixed(t) }

func (f fixed) Now() time.Time { return time.Time(f) }
