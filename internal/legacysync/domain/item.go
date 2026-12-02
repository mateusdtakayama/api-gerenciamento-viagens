package domain

import (
	"fmt"
	"strings"
	"time"

	"mplan/internal/kernel"
)

// TripInput é o registro da viagem como o legado envia. As tags JSON são o
// formato do legado, que este contexto traduz (ADR 0001). Departure e Arrival
// chegam como horário de parede local; viram UTC em Resolve.
type TripInput struct {
	ExternalID  string `json:"external_id"`
	GarageCode  string `json:"garage_code"`
	LineCode    string `json:"line_code"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	Departure   string `json:"departure"`
	Arrival     string `json:"arrival"`
	Status      string `json:"status"`
	UpdatedAt   string `json:"updated_at"`
}

// Validate devolve todos os erros de formato do item, um por campo (o primeiro
// problema do campo), na ordem dos campos. Não trata departure/arrival: eles
// dependem do fuso do terminal (Resolve).
func Validate(in TripInput) []*ItemError {
	fields := []struct {
		name   string
		value  string
		maxLen int
	}{
		{"external_id", in.ExternalID, 12},
		{"garage_code", in.GarageCode, 6},
		{"line_code", in.LineCode, 6},
		{"origin", in.Origin, 0},
		{"destination", in.Destination, 0},
		{"status", in.Status, 0},
		{"updated_at", in.UpdatedAt, 0},
	}
	var errs []*ItemError
	failed := map[string]bool{}
	for _, f := range fields {
		if e := checkField(f.name, f.value, f.maxLen); e != nil {
			errs = append(errs, e)
			failed[f.name] = true
		}
	}
	// Só compara origem e destino quando os dois têm formato válido.
	if !failed["origin"] && !failed["destination"] && in.Origin == in.Destination {
		errs = append(errs, invalidField("destination", "must differ from origin"))
	}
	return errs
}

func checkField(name, value string, maxLen int) *ItemError {
	if value == "" {
		return invalidField(name, "must not be empty")
	}
	if strings.TrimSpace(value) != value {
		return invalidField(name, "must not have leading or trailing whitespace")
	}
	// Os campos com largura vão para o export, que só aceita ASCII
	// imprimível. Sem esta regra, um acento derruba o export do dia.
	if maxLen > 0 {
		if !isPrintableASCII(value) {
			return invalidField(name, "must contain only printable ASCII characters")
		}
		if len(value) > maxLen {
			return invalidField(name, fmt.Sprintf("must have at most %d characters", maxLen))
		}
	}
	switch name {
	case "status":
		if _, ok := kernel.ParseTripStatus(value); !ok {
			return invalidField(name, fmt.Sprintf("must be %q or %q", kernel.StatusScheduled, kernel.StatusCancelled))
		}
	case "updated_at":
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			return invalidField(name, "must be RFC 3339 with offset")
		}
	}
	return nil
}

// isPrintableASCII aceita só bytes de 0x20 a 0x7E, a mesma regra do export.
func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func invalidField(field, msg string) *ItemError {
	return &ItemError{Rule: ErrInvalidField, Field: field, Message: field + " " + msg}
}
