// Package domain é o domínio do contexto legacysync (integração com o legado):
// a validação do registro, a tradução para UTC e a decisão de como aplicar
// cada versão. Puro: importa só a biblioteca padrão e o kernel, e não conhece
// HTTP (ADR 0001).
package domain

import "errors"

// Sentinelas das regras do item. O http.go do contexto mapeia cada uma para o
// code do item na resposta.
var (
	ErrInvalidField     = errors.New("invalid field")
	ErrInvalidLocalTime = errors.New("invalid local time")
	ErrUnknownTerminal  = errors.New("unknown terminal")
	ErrUnknownGarage    = errors.New("unknown garage")
	ErrInvalidInterval  = errors.New("invalid interval")
)

// ErrReleasedByCancellation é o motivo da liberação quando o próprio legado
// cancela uma viagem alocada. Não é falha do item: o item é updated.
var ErrReleasedByCancellation = errors.New("trip was cancelled by the legacy system")

// ItemError é a falha de um item do lote: Rule é a sentinela (para
// errors.Is), Field é o campo culpado (pode ser vazio) e Message é o texto
// para o cliente.
type ItemError struct {
	Rule    error
	Field   string
	Message string
}

func (e *ItemError) Error() string { return e.Message }
func (e *ItemError) Unwrap() error { return e.Rule }
