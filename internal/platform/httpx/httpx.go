// Package httpx padroniza respostas JSON, erros e leitura de corpo nos handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
)

const maxBodyBytes = 1 << 20 // 1MB

// Error é uma resposta de erro. Errors e Violations, quando presentes, listam
// todos os problemas do pedido; o primeiro item é igual a Code e Message.
type Error struct {
	Status     int
	Code       string
	Message    string
	Errors     []Detail
	Violations []Detail
}

// Detail é um item de Errors (Field: o campo do pedido) ou de Violations
// (ConflictingTrip: a viagem em conflito, quando se sabe qual é).
type Detail struct {
	Code            string `json:"code"`
	Message         string `json:"message"`
	Field           string `json:"field,omitempty"`
	ConflictingTrip string `json:"conflicting_trip,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

var ErrInvalidJSON = &Error{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body is not valid JSON for this endpoint"}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("httpx: encode response", "err", err)
	}
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Errors     []Detail `json:"errors,omitempty"`
	Violations []Detail `json:"violations,omitempty"`
}

// WriteError esconde atrás de um 500 os erros que não são *Error. O log do
// erro usa o ctx de r, para levar o request id.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var he *Error
	if !errors.As(err, &he) {
		slog.ErrorContext(r.Context(), "httpx: unhandled error", "err", err)
		he = &Error{Status: http.StatusInternalServerError, Code: "internal_error", Message: "unexpected error"}
	}
	var body errorBody
	body.Error.Code = he.Code
	body.Error.Message = he.Message
	body.Errors = he.Errors
	body.Violations = he.Violations
	WriteJSON(w, he.Status, body)
}

// DecodeJSON lê exatamente um objeto JSON do corpo, rejeitando campos
// desconhecidos e corpos acima de 1MB. Qualquer falha resulta em ErrInvalidJSON.
func DecodeJSON(r *http.Request, v any) error {
	// Sem ResponseWriter, o MaxBytesReader só corta a leitura; o erro tipado
	// permite uma mensagem clara em vez de um "unexpected EOF" do truncamento.
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		msg := err.Error()
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			msg = fmt.Sprintf("request body exceeds %d bytes", tooLarge.Limit)
		}
		return &Error{Status: ErrInvalidJSON.Status, Code: ErrInvalidJSON.Code, Message: msg}
	}
	if dec.More() {
		return &Error{Status: ErrInvalidJSON.Status, Code: ErrInvalidJSON.Code, Message: "body must contain a single JSON value"}
	}
	return nil
}
