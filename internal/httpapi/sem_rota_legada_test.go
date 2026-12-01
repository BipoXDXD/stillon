package httpapi_test

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Uma chamada nova à rota antiga precisa falhar aqui antes de depender da
// remoção dos handlers. A visita a routes.go impede uma varredura vazia.
func TestNenhumChamadorUsaRotaLegada(t *testing.T) {
	raiz, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	padraoGo := regexp.MustCompile(`"/api/v1/(targets|incidents|heartbeats|channels|status-pages)\b`)
	padraoOutros := regexp.MustCompile(`/api/v1/(targets|incidents|heartbeats|channels|status-pages)\b`)
	visitouRotas := false
	for _, entrada := range []string{"internal", "cmd", "web/src", "web/e2e", "deploy", "README.md"} {
		err := filepath.WalkDir(filepath.Join(raiz, entrada), func(caminho string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if diretorioIgnorado(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			relativo, err := filepath.Rel(raiz, caminho)
			if err != nil {
				return err
			}
			if filepath.ToSlash(relativo) == "internal/httpapi/routes.go" {
				visitouRotas = true
			}
			if d.Name() == "rotas_legadas_integration_test.go" {
				return nil
			}
			var padrao *regexp.Regexp
			switch filepath.Ext(caminho) {
			case ".go":
				padrao = padraoGo
			case ".ts", ".tsx", ".sh", ".py", ".md":
				padrao = padraoOutros
			default:
				return nil
			}
			arquivo, err := os.Open(caminho)
			if err != nil {
				return err
			}
			defer arquivo.Close()
			leitor := bufio.NewScanner(arquivo)
			for linha := 1; leitor.Scan(); linha++ {
				texto := leitor.Text()
				if padrao.MatchString(texto) && !strings.Contains(texto, "// rota antiga até o 7.3") {
					t.Errorf("%s:%d: %s", filepath.ToSlash(relativo), linha, strings.TrimSpace(texto))
				}
			}
			return leitor.Err()
		})
		if err != nil {
			t.Errorf("varrer %s: %v", entrada, err)
		}
	}
	if !visitouRotas {
		t.Error("a varredura não visitou internal/httpapi/routes.go; confira a raiz")
	}
}

func diretorioIgnorado(nome string) bool {
	return strings.HasPrefix(nome, ".") || nome == "node_modules" || nome == "vendor" || nome == "testdata"
}
