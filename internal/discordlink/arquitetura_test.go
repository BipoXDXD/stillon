package discordlink

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// pacotesQueLeemOCargo são os únicos que podem tocar o estado do cargo: o
// próprio pacote, as queries geradas, o wiring e a exportação (R4), que lê o
// vínculo da conta para o titular dos dados.
var pacotesQueLeemOCargo = []string{
	"internal/discordlink",
	"internal/storage/db",
	"cmd/stillon",
	"internal/exportacao",
}

const pacoteDaAPIDoDiscord = "github.com/BipoXDXD/stillon/internal/discordapi"

// O cargo nunca autoriza nada no produto. Nos fontes que não são de teste,
// fora dos pacotes acima, nenhum identificador começa com DiscordLink (as
// queries e o modelo da tabela), e quem importa internal/discordapi não usa o
// seletor .Roles (os cargos do membro).
func TestSoODiscordlinkLeOEstadoDoCargo(t *testing.T) {
	raiz, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(raiz, "go.mod")); err != nil {
		t.Fatalf("raiz do módulo não achada em %s: %v", raiz, err)
	}
	fset := token.NewFileSet()
	lidos := 0
	err = filepath.WalkDir(raiz, func(caminho string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		nome := d.Name()
		if d.IsDir() {
			if caminho != raiz && (strings.HasPrefix(nome, ".") || nome == "node_modules" || nome == "testdata" || nome == "web") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(nome, ".go") || strings.HasSuffix(nome, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(raiz, caminho)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for _, p := range pacotesQueLeemOCargo {
			if strings.HasPrefix(rel, p+"/") {
				return nil
			}
		}
		arq, err := parser.ParseFile(fset, caminho, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		lidos++
		importaAPI := false
		for _, imp := range arq.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == pacoteDaAPIDoDiscord {
				importaAPI = true
			}
		}
		ast.Inspect(arq, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if strings.HasPrefix(x.Name, "DiscordLink") {
					t.Errorf("%s: %s lê o vínculo Discord fora de internal/discordlink", fset.Position(x.Pos()), x.Name)
				}
			case *ast.SelectorExpr:
				if importaAPI && x.Sel.Name == "Roles" {
					t.Errorf("%s: .Roles lê os cargos do membro fora de internal/discordlink", fset.Position(x.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if lidos < 100 {
		t.Fatalf("só %d arquivos lidos: a varredura não achou o código", lidos)
	}
}
