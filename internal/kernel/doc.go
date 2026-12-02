// Package kernel é o shared kernel dos três contextos (legacysync, dispatch e
// schedule): o vocabulário que os três usam e que não pode divergir entre eles.
// Só tipos e regras puras: importa apenas a biblioteca padrão, sem banco e sem
// HTTP (ADR 0001).
package kernel
