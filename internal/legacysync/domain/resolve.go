package domain

import (
	"errors"
	"fmt"
	"time"

	"mplan/internal/kernel"
)

// Trip é a viagem já traduzida: instantes em UTC e DepartureLocalDate (a data
// da partida no fuso do terminal de origem).
type Trip struct {
	ExternalID         string
	GarageCode         string
	LineCode           string
	OriginCode         string
	DestinationCode    string
	Departure          time.Time
	Arrival            time.Time
	DepartureLocalDate time.Time
	Status             kernel.TripStatus
	SourceUpdatedAt    time.Time
}

// References são os cadastros que a tradução consulta: o fuso de cada terminal
// e as garagens existentes.
type References struct {
	Zones   kernel.Zones
	Garages map[string]bool
}

// Resolve converte a partida pelo fuso da origem e a chegada pelo do destino.
// Devolve todos os erros de resolução: garagem, origem, destino, partida (se a
// origem existe), chegada (se o destino existe), intervalo (se os dois
// horários converteram) e updated_at.
func Resolve(in TripInput, refs References) (Trip, []*ItemError) {
	var errs []*ItemError
	if !refs.Garages[in.GarageCode] {
		errs = append(errs, &ItemError{Rule: ErrUnknownGarage, Field: "garage_code", Message: fmt.Sprintf("garage_code %q not found", in.GarageCode)})
	}
	originLoc, originOK := refs.Zones.Location(in.Origin)
	if !originOK {
		errs = append(errs, unknownTerminal("origin", in.Origin))
	}
	destLoc, destOK := refs.Zones.Location(in.Destination)
	if !destOK {
		errs = append(errs, unknownTerminal("destination", in.Destination))
	}

	var departure, arrival time.Time
	depOK, arrOK := false, false
	if originOK {
		var err error
		if departure, err = kernel.ToUTC(in.Departure, originLoc); err != nil {
			errs = append(errs, invalidLocalTime("departure", err, originLoc))
		} else {
			depOK = true
		}
	}
	if destOK {
		var err error
		if arrival, err = kernel.ToUTC(in.Arrival, destLoc); err != nil {
			errs = append(errs, invalidLocalTime("arrival", err, destLoc))
		} else {
			arrOK = true
		}
	}
	if depOK && arrOK {
		if _, err := kernel.NewInterval(departure, arrival); err != nil {
			errs = append(errs, &ItemError{Rule: ErrInvalidInterval, Field: "arrival", Message: "arrival must be after departure in UTC"})
		}
	}

	// Validate já confere o formato, mas Resolve não confia nisso: um
	// updated_at zerado venceria qualquer versão gravada como "mais antigo".
	updatedAt, err := time.Parse(time.RFC3339, in.UpdatedAt)
	if err != nil {
		errs = append(errs, invalidField("updated_at", "must be RFC 3339 with offset"))
	}
	if len(errs) > 0 {
		return Trip{}, errs
	}
	// O timestamptz guarda microssegundos. Sem truncar, o valor do lote fica
	// sempre "mais novo" que o gravado e um reenvio vira updated.
	updatedAt = updatedAt.Truncate(time.Microsecond)

	return Trip{
		ExternalID:         in.ExternalID,
		GarageCode:         in.GarageCode,
		LineCode:           in.LineCode,
		OriginCode:         in.Origin,
		DestinationCode:    in.Destination,
		Departure:          departure,
		Arrival:            arrival,
		DepartureLocalDate: kernel.LocalDate(departure, originLoc),
		Status:             kernel.TripStatus(in.Status),
		SourceUpdatedAt:    updatedAt.UTC(),
	}, nil
}

func unknownTerminal(field, code string) *ItemError {
	return &ItemError{Rule: ErrUnknownTerminal, Field: field, Message: fmt.Sprintf("%s %q not found", field, code)}
}

func invalidLocalTime(field string, err error, loc *time.Location) *ItemError {
	reason := "invalid format, expected YYYY-MM-DDThh:mm:ss"
	switch {
	case errors.Is(err, kernel.ErrNonexistentLocalTime):
		reason = "nonexistent local time in " + loc.String()
	case errors.Is(err, kernel.ErrAmbiguousLocalTime):
		reason = "ambiguous local time in " + loc.String()
	}
	return &ItemError{Rule: ErrInvalidLocalTime, Field: field, Message: field + " " + reason}
}
