package config

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Retirar ou atrasar a guarda deve chamar um probe e/ou alterar a saída.
// Os probes não fabricam restauração: aqui só se prova a fronteira inicial.
func TestBackupVolumeInvalidoFalhaAntesDeEfeitos(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	invalidos := []string{"0", "000", "-1", "+1", " 8", "8 ", "1.0", "1e3", "0x10", "1\n2", "abc", "9223372036854775808", strings.Repeat("9", 100)}
	for _, volume := range invalidos {
		for _, existiaAntes := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q/saida_preexistente=%t", volume, existiaAntes), func(t *testing.T) {
				dir := t.TempDir()
				helper := filepath.Join(dir, "snapshot-helper")
				for _, programa := range []string{"dirname", "awk", "mktemp", "snapshot-helper", "psql", "pg_dump", "pg_restore", "wc", "tail", "rm", "ls", "env", "sh", "sed"} {
					writeScript(t, filepath.Join(dir, programa), "#!/bin/sh\nprintf '%s\\n' '"+programa+"' >> \"$REGISTRO/chamadas\"\nexit 73\n")
				}
				script := backupScriptWithHelper(t, dir, helper)
				saida := filepath.Join(dir, "dump")
				saidaAntes := []byte(nil)
				if existiaAntes {
					saidaAntes = []byte("dump sentinela\x00inalterado\n")
					if err := os.WriteFile(saida, saidaAntes, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.CommandContext(ctx, "/bin/sh", script)
				cmd.Env = append(ambienteBackupVolume(dir), "VOLUME_BYTES="+volume)
				texto, codigo := executarBackupVolume(t, cmd)
				chamadas, err := os.ReadFile(filepath.Join(dir, "chamadas"))
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if codigo != 1 || len(chamadas) != 0 {
					t.Errorf("volume inválido iniciou trabalho: código %d, chamadas %q\n%s", codigo, chamadas, texto)
				}
				if !strings.Contains(texto, "VOLUME_BYTES") {
					t.Errorf("recusa sem diagnóstico de VOLUME_BYTES: %s", texto)
				}
				saidaDepois, err := os.ReadFile(saida)
				existeDepois := err == nil
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if existiaAntes != existeDepois || !bytes.Equal(saidaAntes, saidaDepois) {
					t.Fatal("saída alterada pela recusa de volume inválido")
				}
			})
		}
	}
}

// Recusar todo valor ou entregar zeros iniciais ao helper quebra o controle
// positivo. Só a chamada do helper é necessária; ele encerra sem simular SQL.
func TestBackupVolumeOpcionalENormalizacao(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for _, c := range []struct {
		nome, volume, esperado string
		presente               bool
	}{
		{nome: "ausente"},
		{nome: "vazio", presente: true},
		{nome: "um", volume: "1", esperado: "1", presente: true},
		{nome: "oito decimal", volume: "0008", esperado: "8", presente: true},
		{nome: "nove decimal", volume: "09", esperado: "9", presente: true},
		{nome: "máximo", volume: "9223372036854775807", esperado: "9223372036854775807", presente: true},
		{nome: "máximo com zeros", volume: "0009223372036854775807", esperado: "9223372036854775807", presente: true},
	} {
		t.Run(c.nome, func(t *testing.T) {
			dir := t.TempDir()
			helper := filepath.Join(dir, "snapshot-helper")
			writeScript(t, helper, `#!/bin/sh
printf 'helper\n' >> "$REGISTRO/chamadas"
printf '%s' "${VOLUME_BYTES:-}" > "$REGISTRO/volume"
exit 1
`)
			cmd := exec.CommandContext(ctx, "/bin/sh", backupScriptWithHelper(t, dir, helper))
			cmd.Env = ambienteBackupVolume(dir)
			if c.presente {
				cmd.Env = append(cmd.Env, "VOLUME_BYTES="+c.volume)
			}
			texto, codigo := executarBackupVolume(t, cmd)
			if codigo != 1 || readScriptRecord(t, dir, "chamadas") != "helper\n" {
				t.Fatalf("controle positivo não atingiu o helper uma vez: código %d\n%s", codigo, texto)
			}
			if valor := readScriptRecord(t, dir, "volume"); valor != c.esperado {
				t.Fatalf("helper recebeu volume %q, esperado %q", valor, c.esperado)
			}
		})
	}
}

// Trocar 85% ou converter código 4 em 0 deve falhar preservando a prova de
// que o fluxo shell já conferiu o dump antes de avaliar o espaço em disco.
func TestBackupVolumePreservaLimiares(t *testing.T) {
	for _, c := range []struct {
		ocupado     int64
		pct, codigo int
		aviso       bool
	}{
		{ocupado: 6999, pct: 69},
		{ocupado: 7000, pct: 70, aviso: true},
		{ocupado: 8499, pct: 84, aviso: true},
		{ocupado: 8500, pct: 85, codigo: 4},
	} {
		t.Run(fmt.Sprintf("%d_porcento", c.pct), func(t *testing.T) {
			dir, script := prepararBackupDeFronteira(t, c.ocupado)
			cmd := exec.CommandContext(t.Context(), "/bin/sh", script)
			cmd.Env = append(ambienteBackupVolume(dir), "VOLUME_BYTES=10000")
			texto, codigo := executarBackupVolume(t, cmd)
			saida, err := os.ReadFile(filepath.Join(dir, "dump"))
			if err != nil {
				t.Fatal(err)
			}
			if codigo != c.codigo || !strings.Contains(texto, "backup conferido") || len(saida) == 0 {
				t.Fatalf("resultado sem cópia conferida: código %d, esperado %d, bytes %d\n%s", codigo, c.codigo, len(saida), texto)
			}
			if !strings.Contains(texto, fmt.Sprintf("Postgres: %d%% do volume", c.pct)) || strings.Contains(texto, "AVISO:") != c.aviso || strings.Contains(texto, "ERRO: 85%") != (c.codigo == 4) {
				t.Fatalf("percentual ou aviso incorreto: %s", texto)
			}
		})
	}
}

// Ambiente construído por caso: nunca herda VOLUME_BYTES nem PG* da máquina.
func ambienteBackupVolume(dir string) []string {
	return []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "REGISTRO=" + dir,
		"ORIGEM_URL=postgres://stillon_backup:senha-publica@127.0.0.1:5432/stillon?sslmode=disable",
		"PGHOST=127.0.0.1", "PGPASSWORD=restauro-publico", "SAIDA=" + filepath.Join(dir, "dump")}
}

func executarBackupVolume(t *testing.T, cmd *exec.Cmd) (texto string, codigo int) {
	t.Helper()
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() >= 0 {
		return string(out), exit.ExitCode()
	}
	t.Fatalf("executar backup: %v\n%s", err, out)
	return "", -1
}

func snapshotVolume(volume string) *string { return &volume }

// Mesmo shell PG18 usado no backup: só observa a fronteira pré-SQL. O teste
// de snapshot separado conserva dump, restauração e códigos 0/3/4 reais.
func TestBackupVolumeNoShellDeProducao(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cid := snapshotContainer(t, ctx, nil, "--entrypoint", "sh", "-v", dir+":"+dir+":rw", snapshotImage(t, root), "-c", "while :; do sleep 1; done")
	for _, volume := range []string{"0", "000", "-1", "+1", " 8", "8 ", "1.0", "1e3", "0x10", "1\n2", "abc", "9223372036854775808", strings.Repeat("9", 100)} {
		for _, existiaAntes := range []bool{false, true} {
			t.Run(fmt.Sprintf("inválido_%q/saida_preexistente=%t", volume, existiaAntes), func(t *testing.T) {
				caso, err := os.MkdirTemp(dir, "caso-")
				if err != nil {
					t.Fatal(err)
				}
				// O host continua dono mesmo se o probe root escrever sob umask 077.
				if err := os.WriteFile(filepath.Join(caso, "chamadas"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				for _, programa := range []string{"dirname", "awk", "mktemp", "snapshot-helper", "psql", "pg_dump", "pg_restore", "wc", "tail", "rm", "ls", "env", "sh", "sed"} {
					writeScript(t, filepath.Join(caso, programa), "#!/bin/sh\nprintf '%s\\n' '"+programa+"' >> \"$REGISTRO/chamadas\"\nexit 73\n")
				}
				script := backupScriptWithHelper(t, caso, filepath.Join(caso, "snapshot-helper"))
				saida := filepath.Join(caso, "dump")
				var antes []byte
				if existiaAntes {
					antes = []byte("dump sentinela\x00inalterado\n")
					if err := os.WriteFile(saida, antes, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				env := ambienteBackupVolumeNoContainer(caso)
				env["VOLUME_BYTES"] = volume
				texto, codigo := executarBackupVolume(t, snapshotExec(ctx, cid, env, "/bin/sh", script))
				chamadas, err := os.ReadFile(filepath.Join(caso, "chamadas"))
				if err != nil {
					t.Fatal(err)
				}
				if codigo != 1 || len(chamadas) != 0 || !strings.Contains(texto, "VOLUME_BYTES") {
					t.Errorf("recusa tardia no shell PG18: código %d, chamadas %q\n%s", codigo, chamadas, texto)
				}
				depois, err := os.ReadFile(saida)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if existiaAntes != (err == nil) || !bytes.Equal(antes, depois) {
					t.Fatal("shell PG18 alterou saída ao recusar volume")
				}
			})
		}
	}
	for _, c := range []struct{ nome, volume, esperado string }{
		{nome: "ausente"},
		{nome: "vazio"},
		{nome: "um", volume: "1", esperado: "1"},
		{nome: "oito", volume: "0008", esperado: "8"},
		{nome: "nove", volume: "09", esperado: "9"},
		{nome: "máximo", volume: "9223372036854775807", esperado: "9223372036854775807"},
		{nome: "máximo com zeros", volume: "0009223372036854775807", esperado: "9223372036854775807"},
	} {
		t.Run(c.nome, func(t *testing.T) {
			caso, err := os.MkdirTemp(dir, "caso-")
			if err != nil {
				t.Fatal(err)
			}
			// Redirecionamentos do shell root preservam o dono dos registros existentes.
			for _, registro := range []string{"chamadas", "volume"} {
				if err := os.WriteFile(filepath.Join(caso, registro), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			helper := filepath.Join(caso, "snapshot-helper")
			writeScript(t, helper, `#!/bin/sh
printf 'helper\n' >> "$REGISTRO/chamadas"
printf '%s' "${VOLUME_BYTES:-}" > "$REGISTRO/volume"
exit 1
`)
			env := ambienteBackupVolumeNoContainer(caso)
			if c.nome != "ausente" {
				env["VOLUME_BYTES"] = c.volume
			}
			texto, codigo := executarBackupVolume(t, snapshotExec(ctx, cid, env, "/bin/sh", backupScriptWithHelper(t, caso, helper)))
			if codigo != 1 || readScriptRecord(t, caso, "chamadas") != "helper\n" || readScriptRecord(t, caso, "volume") != c.esperado {
				t.Fatalf("shell PG18 perdeu volume opcional/decimal: código %d\n%s", codigo, texto)
			}
		})
	}
}

func ambienteBackupVolumeNoContainer(dir string) map[string]string {
	env := make(map[string]string)
	for _, entrada := range ambienteBackupVolume(dir) {
		chave, valor, _ := strings.Cut(entrada, "=")
		env[chave] = valor
	}
	env["PATH"] = dir + ":/usr/local/bin:/usr/bin:/bin"
	return env
}
