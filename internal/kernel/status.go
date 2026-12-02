package kernel

// TripStatus é o status de uma viagem, como o legado envia e o banco grava.
type TripStatus string

const (
	StatusScheduled TripStatus = "scheduled"
	StatusCancelled TripStatus = "cancelled"
)

// ParseTripStatus aceita só os dois status conhecidos.
func ParseTripStatus(s string) (TripStatus, bool) {
	switch st := TripStatus(s); st {
	case StatusScheduled, StatusCancelled:
		return st, true
	}
	return "", false
}

// Situation é a situação da viagem na escala exportada.
type Situation byte

const (
	SituationAllocated Situation = 'A'
	SituationPending   Situation = 'P'
	SituationCancelled Situation = 'C'
)

// Situation devolve C para viagem cancelada (tem precedência), A para viagem
// alocada e P para viagem sem alocação.
func (s TripStatus) Situation(allocated bool) Situation {
	switch {
	case s == StatusCancelled:
		return SituationCancelled
	case allocated:
		return SituationAllocated
	default:
		return SituationPending
	}
}
