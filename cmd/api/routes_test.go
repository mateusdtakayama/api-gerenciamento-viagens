package main

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"mplan/docs"
	"mplan/internal/kernel"
)

func TestRoutesMatchOpenAPI(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(docs.OpenAPI, &spec); err != nil {
		t.Fatalf("openapi.yaml inválido: %v", err)
	}

	var documented []string
	for path, ops := range spec.Paths {
		for method := range ops {
			documented = append(documented, strings.ToUpper(method)+" "+path)
		}
	}

	var registered []string
	for _, r := range routes(nil, 0, kernel.Zones{}) {
		registered = append(registered, r.pattern)
	}

	slices.Sort(documented)
	slices.Sort(registered)
	if !slices.Equal(documented, registered) {
		t.Errorf("rotas divergentes\nspec:     %v\nregistro: %v", documented, registered)
	}
}
