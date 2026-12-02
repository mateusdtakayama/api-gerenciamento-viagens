package domain

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxVehiclePrefixLen = 6

// driverRegistrationRe aceita só dígitos ASCII; \d em RE2 não casa outros scripts.
var driverRegistrationRe = regexp.MustCompile(`^[0-9]{1,8}$`)

// Assignment é o pedido do despachante: o motorista e o veículo da viagem. As
// tags JSON descrevem o contrato de entrada (ADR 0001).
type Assignment struct {
	DriverRegistration string `json:"driver_registration"`
	VehiclePrefix      string `json:"vehicle_prefix"`
}

// Validate confere o formato dos dois campos e devolve todos os problemas
// (Errors), motorista primeiro; existência e garagem dependem do banco.
func (a Assignment) Validate() error {
	var es []*Error
	if !driverRegistrationRe.MatchString(a.DriverRegistration) {
		es = append(es, InvalidField("driver_registration", "must have 1 to 8 digits"))
	}
	switch {
	case a.VehiclePrefix == "":
		es = append(es, InvalidField("vehicle_prefix", "must not be empty"))
	case strings.TrimSpace(a.VehiclePrefix) != a.VehiclePrefix:
		es = append(es, InvalidField("vehicle_prefix", "must not have leading or trailing whitespace"))
	case utf8.RuneCountInString(a.VehiclePrefix) > maxVehiclePrefixLen:
		es = append(es, InvalidField("vehicle_prefix", "must have at most 6 characters"))
	}
	return join(es)
}
