// Package archtest verifica as fronteiras entre os contextos (ADR 0001) a
// partir dos imports do código de produção. Não tem código de produção.
package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "mplan"

var contexts = []string{"legacysync", "dispatch", "schedule"}

// file é um arquivo de produção (sem _test.go) e os imports dele.
type file struct {
	path    string // relativo à raiz do módulo, com "/"
	pkg     string // caminho de import do pacote
	imports []string
}

func loadFiles(t *testing.T) []file {
	t.Helper()
	root := filepath.Join("..", "..")
	var files []file
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			fl := file{path: rel, pkg: module + "/" + filepath.ToSlash(filepath.Dir(rel))}
			for _, imp := range f.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				fl.imports = append(fl.imports, path)
			}
			files = append(files, fl)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	return files
}

// isStdlib: na biblioteca padrão, o primeiro elemento do caminho não tem ponto.
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") && first != module
}

// contextOf devolve o contexto de um caminho de import ("" se não for um).
func contextOf(path string) string {
	for _, c := range contexts {
		p := module + "/internal/" + c
		if path == p || strings.HasPrefix(path, p+"/") {
			return c
		}
	}
	return ""
}

func isDomain(pkg string) bool {
	return contextOf(pkg) != "" && strings.HasSuffix(pkg, "/domain")
}

// O teste só vale se achar os pacotes que ele protege.
func TestImports_FindsTheLayout(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range loadFiles(t) {
		seen[f.pkg] = true
	}
	for _, want := range []string{
		module + "/internal/kernel",
		module + "/internal/legacysync/domain",
		module + "/internal/dispatch/domain",
		module + "/internal/schedule/domain",
		module + "/internal/platform/httpx",
	} {
		if !seen[want] {
			t.Errorf("pacote %s não encontrado", want)
		}
	}
}

// Regra 1: kernel e domain são puros.
func TestImports_KernelAndDomainArePure(t *testing.T) {
	for _, f := range loadFiles(t) {
		if f.pkg != module+"/internal/kernel" && !isDomain(f.pkg) {
			continue
		}
		for _, imp := range f.imports {
			if !isStdlib(imp) && imp != module+"/internal/kernel" {
				t.Errorf("%s importa %s: kernel e domain só importam a stdlib e o kernel", f.path, imp)
			}
		}
	}
}

// Regra 2: um contexto só usa a API publicada (o pacote raiz) de outro, e só
// no sentido permitido: legacysync → dispatch. schedule só lê.
func TestImports_ContextBoundaries(t *testing.T) {
	allowed := map[string][]string{
		"legacysync": {"dispatch"},
		"dispatch":   nil,
		"schedule":   nil,
	}
	for _, f := range loadFiles(t) {
		from := contextOf(f.pkg)
		if from == "" {
			continue
		}
		for _, imp := range f.imports {
			to := contextOf(imp)
			if to == "" || to == from {
				continue
			}
			if isDomain(imp) {
				t.Errorf("%s importa %s: domain é interno ao contexto %s", f.path, imp, to)
				continue
			}
			if !slices.Contains(allowed[from], to) {
				t.Errorf("%s importa %s: %s não pode depender de %s", f.path, imp, from, to)
			}
		}
	}
}

// Regra 3: a plataforma não conhece os contextos.
func TestImports_PlatformDoesNotImportContexts(t *testing.T) {
	for _, f := range loadFiles(t) {
		if !strings.HasPrefix(f.pkg, module+"/internal/platform") {
			continue
		}
		for _, imp := range f.imports {
			if contextOf(imp) != "" {
				t.Errorf("%s importa %s: platform não importa contexto", f.path, imp)
			}
		}
	}
}

// Regra 4: dentro dos contextos, só os http.go falam HTTP.
func TestImports_OnlyHTTPFilesUseHttpx(t *testing.T) {
	for _, f := range loadFiles(t) {
		if contextOf(f.pkg) == "" || filepath.Base(f.path) == "http.go" {
			continue
		}
		for _, imp := range f.imports {
			if imp == module+"/internal/platform/httpx" || imp == "net/http" {
				t.Errorf("%s importa %s: só o http.go do contexto conhece HTTP", f.path, imp)
			}
		}
	}
}
