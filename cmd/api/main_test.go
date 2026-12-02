package main

import (
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// O binário leva a tzdata: sem a do sistema, o time.LoadLocation cai na
// embutida e os fusos dos terminais continuam carregando.
func TestMainEmbedsTzdata(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	for _, imp := range f.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path == "time/tzdata" {
			return
		}
	}
	t.Error(`main.go não importa _ "time/tzdata"`)
}
