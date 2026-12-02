// Package docs embute a spec OpenAPI no binário, para a API servir em /docs.
package docs

import _ "embed"

//go:embed openapi.yaml
var OpenAPI []byte
