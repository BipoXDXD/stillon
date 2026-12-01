"""O ensaio do piso preserva limites e não leva segredos à pilha.

A classe de limites executa o roteiro completo com curl/docker falsos e
jq real, sem rede ou daemon. Ela valida as recusas e a conferência de estado
do roteiro; o ensaio com aplicação e banco reais continua obrigatório.

O ensaiar-piso.sh roda de verdade, numa cópia do repositório com um .env de
canário (onde o dono guarda a chave real). Um `docker` falso no PATH aceita a
inspeção das imagens e o `down`; no `docker compose up`, ele roda o
`docker compose config` real, com o ambiente que o script montou, e falha para
o script parar ali. Nada sobe: o config só resolve o compose.yaml. Sem o
docker compose, o teste falha (não pula).
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
import uuid
from pathlib import Path
from typing import Any

ROOT = next(p for p in Path(__file__).resolve().parents if (p / ".git").exists())
SCRIPT = ROOT / "deploy" / "ci" / "ensaiar-piso.sh"
COMPOSE = ROOT / "compose.yaml"
SHELL = shutil.which("sh") or "/bin/sh"
# Onde o compose.yaml usa cada variável: o app envia e-mail; o seed cadastra
# os alvos extras, que o sondador visitaria.
SERVICO = {"RESEND_API_KEY": "app", "EMAIL_FROM": "app", "DEMO_TARGETS_EXTRA": "seed"}
VARIAVEIS = tuple(SERVICO)

DOCKER_FALSO = """#!/bin/sh
case "$1 $2" in
    "image inspect"|"compose down"|"compose logs") exit 0 ;;
    "compose up")
        "$DOCKER_REAL" compose config --format json >"$CONFIG_SAIDA" || exit 3
        exit 1 ;;
esac
echo "docker falso: chamada inesperada: $*" >&2
exit 4
"""

# O script exige curl e jq no PATH, mas para antes de usá-los.
FERRAMENTA_INERTE = "#!/bin/sh\necho \"chamada inesperada: $0 $*\" >&2\nexit 4\n"

# Contrato controlado do piso recente, independente do script: 31536000 s é
# válido; 31536001 s recebe 400/out_of_range sem alterar o período gravado.
# curl e docker são processos falsos locais; sh e jq executam de verdade.
CLI_DO_LIMITE = r'''
import json, os, sys
from pathlib import Path
from urllib.parse import urlsplit

arquivo = Path(os.environ["ESTADO_DO_LIMITE"])
estado = json.loads(arquivo.read_text())
args = sys.argv[1:]

def gravar():
    arquivo.write_text(json.dumps(estado))

def inesperado():
    sys.exit("CLI do limite: chamada inesperada: " + repr(args))

if Path(sys.argv[0]).name == "docker":
    if args[:2] == ["image", "inspect"]:
        sys.exit(0)
    if args[:2] == ["compose", "up"]:
        estado["trocas"].append(os.environ["STILLON_TAG"])
    elif args[:2] == ["compose", "exec"]:
        consulta = "SELECT period_sec FROM heartbeats WHERE id = 'h1'"
        if args != ["compose", "exec", "-T", "db", "psql", "-U", "postgres",
                    "-d", "stillon", "-Atq", "-c", consulta]:
            inesperado()
        estado["consultas"].append(consulta)
        print(estado["tarefas"]["h1"]["schedule"]["period_sec"])
    elif args[:2] not in (["compose", "down"], ["compose", "logs"]):
        inesperado()
    gravar()
    sys.exit(0)

metodo = args[args.index("-X") + 1]
caminho = urlsplit(next(a for a in args if a.startswith("http://"))).path
entrada = args[args.index("-d") + 1] if "-d" in args else sys.stdin.read()
corpo = json.loads(entrada) if entrada else {}
estado["pedidos"].append({"metodo": metodo, "caminho": caminho, "corpo": corpo})
base = "/api/v1/projects/p1/heartbeats"
resposta, codigo = {}, 404

if (metodo, caminho) == ("POST", "/api/v1/auth/login"):
    resposta, codigo = {"access_token": "token-do-teste"}, 200
elif (metodo, caminho) == ("GET", "/api/v1/projects"):
    resposta, codigo = {"items": [{"id": "p1", "is_default": True, "role": "owner"}]}, 200
elif metodo == "POST" and caminho.startswith("/ping/"):
    if caminho.endswith("/log"):
        estado["eventos"].append({"kind": "log"})
    codigo = 200
elif caminho == base:
    if metodo == "POST" and 60 <= corpo["schedule"]["period_sec"] <= 31536000:
        ident = "h" + str(len(estado["tarefas"]) + 1)
        resposta = {**corpo, "id": ident, "state": "new",
                    "ping_url": "http://127.0.0.1:18089/ping/" + ident}
        estado["tarefas"][ident] = resposta
        codigo = 201
    elif metodo == "GET":
        resposta, codigo = {"items": list(estado["tarefas"].values())}, 200
elif caminho.startswith(base + "/"):
    partes = caminho[len(base) + 1:].split("/")
    tarefa = estado["tarefas"][partes[0]]
    acao = "/".join(partes[1:])
    if (metodo, acao) == ("POST", "clone"):
        ident = "h" + str(len(estado["tarefas"]) + 1)
        resposta = {**tarefa, "id": ident}
        estado["tarefas"][ident] = resposta
        codigo = 201
    elif (metodo, acao) == ("POST", "events/clear"):
        codigo = 204
    elif (metodo, acao) == ("POST", "ping-now"):
        codigo = 200
    elif (metodo, acao) == ("GET", "events"):
        resposta, codigo = {"items": estado["eventos"]}, 200
    elif (metodo, acao) == ("GET", ""):
        resposta, codigo = tarefa, 200
    elif (metodo, acao) == ("PATCH", ""):
        periodo = corpo.get("schedule", {}).get("period_sec", 60)
        if periodo > 31536000:
            if estado["corromper_acima"]:
                tarefa["schedule"] = corpo["schedule"]
            resposta = {"error": "validation_failed", "fields": {"period_sec": "out_of_range"}}
            codigo = estado["resposta_acima"]
        else:
            tarefa.update(corpo)
            if corpo.get("enabled") is False:
                tarefa["state"] = "paused"
            resposta, codigo = tarefa, 200

gravar()
Path(args[args.index("-o") + 1]).write_text(json.dumps(resposta))
print(codigo, end="")
'''


class EnsaioDoPisoLimitesTests(unittest.TestCase):
    """Roda o shell inteiro sem Docker real, com limites HTTP controlados."""

    def setUp(self) -> None:
        self.assertIsNotNone(shutil.which("jq"), "falta o jq usado pelo script")
        diretorio = tempfile.TemporaryDirectory(prefix="ensaio-piso-limites-")
        self.addCleanup(diretorio.cleanup)
        base = Path(diretorio.name)
        self.script = base / "repo" / "deploy" / "ci" / SCRIPT.name
        self.script.parent.mkdir(parents=True)
        shutil.copy2(SCRIPT, self.script)
        binarios = base / "bin"
        binarios.mkdir()
        for nome in ("docker", "curl"):
            caminho = binarios / nome
            caminho.write_text(f"#!{sys.executable}\n" + CLI_DO_LIMITE)
            caminho.chmod(0o755)
        self.estado = base / "estado.json"
        self.estado.write_text(json.dumps({"tarefas": {}, "eventos": [], "pedidos": [],
                                          "trocas": [], "consultas": [],
                                          "resposta_acima": 400, "corromper_acima": False}))
        self.ambiente = {**os.environ, "PATH": f"{binarios}{os.pathsep}{os.environ.get('PATH', '')}",
                         "ESTADO_DO_LIMITE": str(self.estado), "TMPDIR": str(base), "UP_ARGS": ""}

    def rodar(self) -> subprocess.CompletedProcess[str]:
        return subprocess.run([SHELL, str(self.script), "piso-controlado", "branch-controlado"],
                              capture_output=True, text=True, check=False, timeout=30, env=self.ambiente)

    def configurar(self, **mudancas: Any) -> None:
        self.estado.write_text(json.dumps({**json.loads(self.estado.read_text()), **mudancas}))

    def test_ensaio_aceita_teto_recusa_acima_e_preserva_periodo(self) -> None:
        resultado = self.rodar()
        self.assertEqual(resultado.returncode, 0, resultado.stderr)
        self.assertIn("piso piso-controlado ensaiado sobre o schema de branch-controlado", resultado.stdout)
        estado = json.loads(self.estado.read_text())
        periodos = [p["corpo"]["schedule"]["period_sec"] for p in estado["pedidos"]
                    if p["metodo"] == "PATCH" and "schedule" in p["corpo"]]
        self.assertEqual(periodos, [31536000, 31536001])
        self.assertEqual(estado["tarefas"]["h1"]["schedule"]["period_sec"], 31536000)
        self.assertEqual(estado["trocas"], ["branch-controlado", "piso-controlado", "branch-controlado"])
        self.assertEqual(estado["consultas"], ["SELECT period_sec FROM heartbeats WHERE id = 'h1'"])

    def test_ensaio_recusa_sucesso_acima_do_limite(self) -> None:
        self.configurar(resposta_acima=200)
        resultado = self.rodar()
        self.assertEqual(resultado.returncode, 1, resultado.stderr)
        self.assertIn("31536001 no piso deu 200, queria 400", resultado.stderr)

    def test_ensaio_detecta_periodo_corrompido_apos_recusa(self) -> None:
        self.configurar(corromper_acima=True)
        resultado = self.rodar()
        self.assertEqual(resultado.returncode, 1, resultado.stderr)
        self.assertIn("period_sec no banco virou '31536001' depois do PATCH recusado", resultado.stderr)


class EnsaioDoPisoSemSegredoTests(unittest.TestCase):
    def setUp(self) -> None:
        docker = shutil.which("docker")
        if docker is None:
            self.fail("falta o docker: este teste precisa do `docker compose config`")
        self.docker_real = docker
        versao = subprocess.run(  # noqa: S603 - argumentos fixos
            [docker, "compose", "version"], capture_output=True, text=True, check=False, timeout=60
        )
        self.assertEqual(versao.returncode, 0, f"falta o docker compose: {versao.stderr}")

        diretorio = tempfile.TemporaryDirectory(prefix="ensaio-piso-env-")
        self.addCleanup(diretorio.cleanup)
        base = Path(diretorio.name)
        self.raiz = base / "repo"
        (self.raiz / "deploy" / "ci").mkdir(parents=True)
        shutil.copy2(SCRIPT, self.raiz / "deploy" / "ci" / SCRIPT.name)
        shutil.copy2(COMPOSE, self.raiz / "compose.yaml")

        self.canario = f"CANARY-{uuid.uuid4()}"
        (self.raiz / ".env").write_text(
            f"RESEND_API_KEY=re_{self.canario}\n"
            f"EMAIL_FROM=StillOn <{self.canario}@exemplo.invalid>\n"
            f"DEMO_TARGETS_EXTRA=https://{self.canario.lower()}.exemplo.invalid\n"
        )

        self.binarios = base / "bin"
        self.binarios.mkdir()
        self.instalar("docker", DOCKER_FALSO)
        self.instalar("curl", FERRAMENTA_INERTE)
        self.instalar("jq", FERRAMENTA_INERTE)
        self.config_saida = base / "config.json"

    def instalar(self, nome: str, conteudo: str) -> None:
        caminho = self.binarios / nome
        caminho.write_text(conteudo)
        caminho.chmod(0o755)

    def ambiente_limpo(self) -> dict[str, str]:
        ambiente = {
            chave: valor
            for chave, valor in os.environ.items()
            if chave not in VARIAVEIS and not chave.startswith(("COMPOSE_", "STILLON_"))
        }
        ambiente["PATH"] = f"{self.binarios}{os.pathsep}{ambiente.get('PATH', '')}"
        ambiente["DOCKER_REAL"] = self.docker_real
        ambiente["CONFIG_SAIDA"] = str(self.config_saida)
        return ambiente

    def config_do_ensaio(self, ambiente: dict[str, str]) -> dict[str, Any]:
        """Roda o ensaio até o `up` e devolve o compose resolvido com o ambiente dele."""
        resultado = subprocess.run(  # noqa: S603 - argumentos controlados pelo teste
            [SHELL, str(self.raiz / "deploy" / "ci" / SCRIPT.name), "piso-falso", "branch-falso"],
            capture_output=True,
            text=True,
            check=False,
            timeout=120,
            env=ambiente,
        )
        self.assertTrue(
            self.config_saida.is_file(),
            f"o ensaio não chegou ao docker compose up (código {resultado.returncode}):\n"
            f"{resultado.stdout}\n{resultado.stderr}",
        )
        self.assertNotEqual(resultado.returncode, 0, "o docker falso devia parar o ensaio no up")
        self.assertIn("docker compose up --wait com a tag branch-falso", resultado.stderr)
        config: dict[str, Any] = json.loads(self.config_saida.read_text())
        return config

    def valores(self, config: dict[str, Any]) -> dict[str, str]:
        servicos = config["services"]
        for variavel, servico in SERVICO.items():
            self.assertIn(
                variavel, servicos[servico]["environment"],
                f"o compose.yaml não passa mais {variavel} ao {servico}",
            )
        return {v: servicos[s]["environment"][v] for v, s in SERVICO.items()}

    def assert_sem_canario(self, config: dict[str, Any]) -> None:
        for variavel, valor in self.valores(config).items():
            self.assertEqual(valor, "", f"{variavel} chegou a {SERVICO[variavel]}: {valor!r}")
        self.assertNotIn(self.canario.lower(), json.dumps(config).lower())

    def test_controle_o_env_de_canario_chega_a_pilha_sem_o_script(self) -> None:
        # Sem este controle, um .env que o compose não lesse faria o teste
        # principal passar sem testar nada.
        resultado = subprocess.run(  # noqa: S603 - argumentos controlados pelo teste
            [self.docker_real, "compose", "config", "--format", "json"],
            capture_output=True,
            text=True,
            check=False,
            timeout=120,
            cwd=self.raiz,
            env=self.ambiente_limpo(),
        )
        self.assertEqual(resultado.returncode, 0, resultado.stderr)
        for variavel, valor in self.valores(json.loads(resultado.stdout)).items():
            self.assertIn(self.canario.lower(), valor.lower(), variavel)

    def test_o_ensaio_nao_leva_a_pilha_o_canario_do_env(self) -> None:
        config = self.config_do_ensaio(self.ambiente_limpo())

        self.assert_sem_canario(config)

    def test_o_ensaio_nao_leva_a_pilha_o_canario_do_shell(self) -> None:
        ambiente = self.ambiente_limpo()
        for variavel in VARIAVEIS:
            ambiente[variavel] = f"{variavel}-shell-{self.canario}"

        config = self.config_do_ensaio(ambiente)

        self.assert_sem_canario(config)


if __name__ == "__main__":
    unittest.main()
