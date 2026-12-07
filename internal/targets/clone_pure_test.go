package targets

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BipoXDXD/stillon/internal/storage/db"
)

func TestCloneNameTruncatesAndCleansBoundary(t *testing.T) {
	t.Run("nome curto ganha só o sufixo", func(t *testing.T) {
		got := cloneName("API Principal")
		if got != "API Principal"+CloneSuffix {
			t.Fatalf("cloneName = %q", got)
		}
	})

	t.Run("nome com 100 runas é truncado para caber no teto com sufixo", func(t *testing.T) {
		longo := strings.Repeat("á", maxNameRunes)
		got := cloneName(longo)
		if utf8.RuneCountInString(got) != maxNameRunes {
			t.Fatalf("comprimento = %d runas, queria %d (%q)", utf8.RuneCountInString(got), maxNameRunes, got)
		}
		if !strings.HasSuffix(got, CloneSuffix) {
			t.Fatalf("cloneName %q sem sufixo %q", got, CloneSuffix)
		}
		if motivo := motivoDoNome(got); motivo != "" {
			t.Fatalf("motivoDoNome(%q) = %q", got, motivo)
		}
	})

	t.Run("corte remove espaço, Cf e combinante órfão na borda", func(t *testing.T) {
		caben := maxNameRunes - utf8.RuneCountInString(CloneSuffix)
		// 90 letras + espaço + acento combinante + letra extra -> corta na posição 92 e limpa o combinante e o espaço.
		nome := strings.Repeat("a", caben-2) + " \u0301b"
		got := cloneName(nome)
		want := strings.Repeat("a", caben-2) + CloneSuffix
		if got != want {
			t.Fatalf("cloneName = %q, queria %q", got, want)
		}
	})
}

// Alarme para quem mexe em InsertTargetParams: todo campo precisa ser tratado
// conscientemente pelo Clone (via fieldsDaLinha / insertTargetParams).
func TestInsertTargetParamsFieldsAreAccountedForInClone(t *testing.T) {
	camposCopiados := []string{
		"Kind", "Name", "URL", "Method", "IntervalSec", "TimeoutMS", "ExpectedStatus",
		"DegradedThresholdMS", "Enabled", "TlsWarn", "TlsWarnDays",
		"ContentMode", "ContentValue", "ContentJsonPointer",
		"DnsRecordType", "DnsExpected",
	}
	camposGeradosOuReselados := []string{
		"ID", "ProjectID", "UserID", "HeadersEnc", "NextRunAt", "CreatedAt",
	}

	tipo := reflect.TypeFor[db.InsertTargetParams]()
	naStruct := make([]string, 0, tipo.NumField())
	for campo := range tipo.Fields() {
		naStruct = append(naStruct, campo.Name)
	}
	decididos := slices.Concat(camposCopiados, camposGeradosOuReselados)
	slices.Sort(naStruct)
	slices.Sort(decididos)
	if !slices.Equal(naStruct, decididos) {
		t.Fatalf("InsertTargetParams tem %v, mas o alarme do Clone lista %v", naStruct, decididos)
	}
}
