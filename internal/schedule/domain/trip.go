// Package domain é o domínio do contexto schedule (escala do dia e export, só
// leitura): a viagem como a escala a mostra, a data pedida e os erros. Puro:
// importa só a biblioteca padrão e o kernel (ADR 0001).
package domain

import (
	"errors"
	"time"

	"mplan/internal/kernel"
)

var ErrGarageNotFound = errors.New("schedule: garage not found")

type Allocation struct {
	DriverRegistration string
	VehiclePrefix      string
}

// Trip é uma viagem da escala: Departure no fuso do terminal de origem e
// Arrival no do destino. Allocation é nil quando a viagem não está alocada.
type Trip struct {
	ExternalID  string
	LineCode    string
	Origin      string
	Destination string
	Departure   time.Time
	Arrival     time.Time
	Status      kernel.TripStatus
	Allocation  *Allocation
}

// Situation é a situação A/P/C da viagem (regra do kernel).
func (t Trip) Situation() kernel.Situation {
	return t.Status.Situation(t.Allocation != nil)
}
