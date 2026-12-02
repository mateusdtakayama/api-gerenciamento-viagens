// Package domain é o domínio do contexto dispatch (alocação e cancelamento):
// a política de sobreposição e descanso, a validação do pedido e os erros das
// regras. Puro: importa só a biblioteca padrão e o kernel, e não conhece status
// HTTP (ADR 0001).
package domain

import (
	"errors"
	"fmt"
)

// Sentinelas das regras. O http.go do contexto mapeia cada uma para status e
// code; o domínio não conhece HTTP.
var (
	ErrTripNotFound          = errors.New("trip not found")
	ErrTripCancelled         = errors.New("trip is cancelled")
	ErrUnknownDriver         = errors.New("unknown driver")
	ErrUnknownVehicle        = errors.New("unknown vehicle")
	ErrDriverGarageMismatch  = errors.New("driver from another garage")
	ErrVehicleGarageMismatch = errors.New("vehicle from another garage")
	ErrInvalidField          = errors.New("invalid field")
	ErrDriverOverlap         = errors.New("driver overlap")
	ErrDriverRest            = errors.New("driver rest violation")
	ErrVehicleOverlap        = errors.New("vehicle overlap")
)

// Error é a falha de uma regra: Rule é a sentinela (para errors.Is) e Message
// é o texto para o cliente. Field é o campo do pedido com problema (erros do
// corpo); ConflictingTrip é a viagem em conflito (vazio quando só a exclusion
// constraint percebeu o conflito).
type Error struct {
	Rule            error
	Message         string
	Field           string
	ConflictingTrip string
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Rule }

// Errors junta todos os problemas de um pedido, na ordem em que a resposta os
// lista. Nunca é vazio. Para errors.Is, errors.As e Error(), vale o primeiro:
// é ele que a resposta destaca.
type Errors []*Error

func (es Errors) Error() string { return es[0].Message }
func (es Errors) Unwrap() error { return es[0] }

// join devolve nil para uma lista vazia, sem o typed nil de um Errors nulo.
func join(es []*Error) error {
	if len(es) == 0 {
		return nil
	}
	return Errors(es)
}

// Resource é o recurso alocado à viagem. Os dois seguem as mesmas regras de
// existência e de garagem, com sentinelas próprias.
type Resource int

const (
	Driver Resource = iota
	Vehicle
)

func (r Resource) String() string {
	if r == Driver {
		return "driver"
	}
	return "vehicle"
}

// Field é o campo do pedido que identifica o recurso.
func (r Resource) Field() string {
	if r == Driver {
		return "driver_registration"
	}
	return "vehicle_prefix"
}

func TripNotFound(externalID string) error {
	return &Error{Rule: ErrTripNotFound, Message: fmt.Sprintf("trip %s not found", externalID)}
}

func TripCancelled(externalID string) error {
	return &Error{Rule: ErrTripCancelled, Message: fmt.Sprintf("trip %s is cancelled", externalID)}
}

func UnknownResource(r Resource, key string) *Error {
	rule := ErrUnknownDriver
	if r == Vehicle {
		rule = ErrUnknownVehicle
	}
	return &Error{Rule: rule, Message: fmt.Sprintf("%s %s not found", r, key), Field: r.Field()}
}

func GarageMismatch(r Resource, key, resourceGarage, tripGarage string) *Error {
	rule := ErrDriverGarageMismatch
	if r == Vehicle {
		rule = ErrVehicleGarageMismatch
	}
	return &Error{Rule: rule, Field: r.Field(),
		Message: fmt.Sprintf("%s %s belongs to garage %s, trip belongs to %s", r, key, resourceGarage, tripGarage)}
}

func InvalidField(field, msg string) *Error {
	return &Error{Rule: ErrInvalidField, Message: field + " " + msg, Field: field}
}

// ResourceErrors junta os problemas de cadastro e garagem do motorista e do
// veículo, nessa ordem; nil se os dois servem.
func ResourceErrors(driver, vehicle *Error) error {
	var es []*Error
	for _, e := range []*Error{driver, vehicle} {
		if e != nil {
			es = append(es, e)
		}
	}
	return join(es)
}

var conflictMessages = map[error]string{
	ErrDriverOverlap:  "driver is already allocated to overlapping trip %s",
	ErrDriverRest:     "driver would not have the minimum rest relative to trip %s",
	ErrVehicleOverlap: "vehicle is already allocated to overlapping trip %s",
}

// Err transforma um conflito achado por Check em erro de domínio.
func (c Conflict) Err() *Error {
	return &Error{Rule: c.Rule, Message: fmt.Sprintf(conflictMessages[c.Rule], c.With), ConflictingTrip: c.With}
}

// Violations transforma os conflitos de Check em um erro com todos eles; nil
// se a lista é vazia.
func Violations(cs []Conflict) error {
	es := make([]*Error, len(cs))
	for i, c := range cs {
		es[i] = c.Err()
	}
	return join(es)
}

// ConstraintConflict é o conflito que só a exclusion constraint do banco
// percebeu (rede de segurança): não se sabe com qual viagem.
func ConstraintConflict(r Resource) error {
	if r == Driver {
		return &Error{Rule: ErrDriverOverlap, Message: "driver is already allocated to an overlapping trip"}
	}
	return &Error{Rule: ErrVehicleOverlap, Message: "vehicle is already allocated to an overlapping trip"}
}
