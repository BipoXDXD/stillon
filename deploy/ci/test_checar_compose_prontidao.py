"""O compose só admite login após prontidão HTTP pelo endereço publicado.

Executa o shell real com curl/docker/date/sleep/grep/wc falsos, sem daemon ou
rede. Relógio e esperas são virtuais; não espera90s de verdade. Os processos
temporários ficam dentro do checkout e são removidos ao terminar cada caso.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "deploy/ci/checar-compose.sh"
SHELL = shutil.which("sh") or "/bin/sh"

CLI_FALSA = r'''
import json,os,sys
from pathlib import Path
from urllib.parse import urlsplit
p=Path(os.environ['ESTADO_PRONTIDAO'])
e=json.loads(p.read_text());args=sys.argv[1:];cli=Path(__file__).name
def salvar():p.write_text(json.dumps(e))
def registrar(**dados):e['eventos'].append({'ms':e['ms'],'geracao':e['geracao'],**dados})
def erro():
 registrar(tipo='cli-inesperada',cli=cli);salvar();raise SystemExit(97)
def opcao(*nomes):
 for nome in nomes:
  if nome in args:return args[args.index(nome)+1]
  for a in args:
   if a.startswith(nome+'='):return a.split('=',1)[1]
 return None
if cli=='date':
 if args==['+%s%N']:print(1700000000000000000+e['ms']*1000000)
 elif args==['+%s']:print(1700000000+e['ms']//1000)
 else:erro()
elif cli=='sleep':
 if len(args)!=1:erro()
 e['ms']+=round(float(args[0])*1000);salvar()
elif cli=='docker':
 if args[:2]==['compose','up']:
  e['geracao']+=1;e['pronto']=False;e['indice_ready']=0
  registrar(tipo='up')
  if e['caso']=='terceiro503':e['ms']+=10000
  salvar()
 elif args==['compose','down']:registrar(tipo='down');salvar()
 elif args==['compose','logs']:registrar(tipo='logs');salvar()
 elif args[:2]==['compose','exec'] and '-c' in args:
  sql=args[args.index('-c')+1]
  registrar(tipo='sql',pronto=e['pronto'])
  if 'rolsuper' in sql:valor='false false'
  elif 'tableowner' in sql:valor='0'
  elif 'FROM users' in sql:valor='1'
  elif 'FROM sessions' in sql:valor='0'
  elif 'FROM targets' in sql:valor='1'
  else:erro()
  salvar();print(valor)
 else:erro()
elif cli=='curl':
 urls=[a for a in args if a.startswith('http://') or a.startswith('https://')]
 if len(urls)!=1:erro()
 u=urlsplit(urls[0]);metodo=opcao('-X','--request') or 'GET'
 descarte=opcao('-o','--output')=='/dev/null';escrever=opcao('-w','--write-out')
 sensivel=any(a in args for a in ['-d','--data','--data-raw','--data-binary','-H','--header','-b','--cookie','-u','--user'])
 if u.scheme!='http' or u.hostname!='127.0.0.1' or u.port!=61598:
  registrar(tipo='destino-errado',host=u.hostname,porta=u.port);salvar();raise SystemExit(7)
 if u.path=='/readyz':
  if e['caso']=='permanente52':exit,codigo=52,'000'
  elif e['caso']=='permanente503':exit,codigo=0,'503'
  elif e['caso']=='terceiro503' and e['geracao']==3:exit,codigo=0,'503'
  elif e['caso'] in ['login401','terceiro503']:exit,codigo=0,'200'
  else:exit,codigo=[(52,'000'),(0,'503'),(0,'200')][min(e['indice_ready'],2)]
  maximo=opcao('--max-time','-m')
  if codigo=='503' and ('-f' in args or '--fail' in args):exit=22
  registrar(tipo='ready',metodo=metodo,path=u.path,exit=exit,status=codigo,
            sensivel=sensivel,descarte=descarte,max_time=maximo)
  e['indice_ready']+=1
  if e['caso'].startswith('permanente') or (e['caso']=='terceiro503' and e['geracao']==3):
   e['ms']+=min(30000,round(float(maximo)*1000)) if maximo else 30000
  if codigo=='200':e['pronto']=True
  salvar()
  if escrever:sys.stdout.write(codigo)
  raise SystemExit(exit)
 if metodo=='POST' and u.path=='/api/v1/auth/login':
  registrar(tipo='login',pronto=e['pronto']);salvar()
  if not e['pronto']:
   if escrever:sys.stdout.write('000')
   raise SystemExit(52)
  if escrever:sys.stdout.write('401' if e['caso']=='login401' else '200')
 elif metodo=='GET' and u.path=='/':
  registrar(tipo='raiz',pronto=e['pronto']);salvar()
  if not e['pronto']:raise SystemExit(52)
  sys.stdout.write("Content-Security-Policy: script-src 'nonce-falso'\n\n<script src=\"/assets/index-falso.js\"></script>")
 else:erro()
elif cli=='wc':
 if args!=['-w']:erro()
 print(len(sys.stdin.read().split()))
elif cli=='grep':
 dados=sys.stdin.read()
 if args==['-q','src="/assets/index-']:ok='src="/assets/index-' in dados
 elif args==['-qi',"^content-security-policy:.*'nonce-"]:ok='content-security-policy:' in dados.lower() and "'nonce-" in dados
 else:erro()
 raise SystemExit(0 if ok else 1)
else:erro()
'''


class ChecarComposeProntidao(unittest.TestCase):
    def executar(self, caso: str) -> tuple[subprocess.CompletedProcess[str], dict]:
        # Nunca usa /tmp ou o Docker/curl reais do PATH do usuário.
        with tempfile.TemporaryDirectory(prefix=".prontidao-", dir=ROOT / "deploy/ci") as local:
            pasta = Path(local)
            binarios = pasta / "bin"
            binarios.mkdir()
            for nome in ("docker", "curl", "date", "sleep", "grep", "wc"):
                comando = binarios / nome
                comando.write_text("#!" + sys.executable + "\n" + CLI_FALSA)
                comando.chmod(0o700)
            estado = pasta / "estado.json"
            estado.write_text(json.dumps({"caso": caso, "ms": 0, "geracao": 0,
                                         "pronto": False, "indice_ready": 0, "eventos": []}))
            env = {"PATH": str(binarios), "ESTADO_PRONTIDAO": str(estado),
                   "STILLON_PORT": "61598", "COMPOSE_PROJECT_NAME": "stillon-falso-prontidao",
                   "UP_ARGS": "--no-build --pull never --wait-timeout 120",
                   "TMPDIR": str(pasta), "PYTHONDONTWRITEBYTECODE": "1", "LC_ALL": "C"}
            resultado = subprocess.run([SHELL, str(SCRIPT)], cwd=ROOT, env=env,
                                       text=True, capture_output=True, timeout=15)
            dados = json.loads(estado.read_text())
        self.assertFalse(any(e["tipo"] in ("cli-inesperada", "destino-errado") for e in dados["eventos"]))
        return resultado, dados

    def conferir_probes(self, dados: dict) -> None:
        probes = [e for e in dados["eventos"] if e["tipo"] == "ready"]
        self.assertTrue(probes, "a publicação precisa de observação HTTP própria")
        for e in probes:
            self.assertEqual((e["metodo"], e["path"], e["sensivel"], e["descarte"]),
                             ("GET", "/readyz", False, True))
            self.assertIsNotNone(e["max_time"], "uma conexão muda não pode furar o teto total")
            self.assertGreater(float(e["max_time"]), 0)
            self.assertLessEqual(float(e["max_time"]), 90)

    def test_transporte52_e_503_aguardam_200_antes_dos_logins_originais(self):
        r, dados = self.executar("transitorio")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.conferir_probes(dados)
        logins = [e for e in dados["eventos"] if e["tipo"] == "login"]
        self.assertEqual([e["geracao"] for e in logins], [1, 3])
        self.assertTrue(all(e["pronto"] for e in logins))
        self.assertTrue(all(e.get("pronto", True) for e in dados["eventos"] if e["tipo"] in ("login", "sql", "raiz")))
        for geracao in (1, 2, 3):
            probes = [e for e in dados["eventos"] if e["tipo"] == "ready" and e["geracao"] == geracao]
            self.assertEqual([e["status"] for e in probes], ["000", "503", "200"])
            self.assertEqual((probes[0]["exit"], probes[-1]["exit"]), (52, 0))
            self.assertTrue(all(b["ms"] - a["ms"] >= 1000 for a, b in zip(probes, probes[1:])))
            up = next(e for e in dados["eventos"] if e["tipo"] == "up" and e["geracao"] == geracao)
            self.assertEqual(probes[0]["ms"], up["ms"], "a primeira observação não precisa de espera cega")
            for login in (e for e in logins if e["geracao"] == geracao):
                self.assertEqual(login["ms"], probes[-1]["ms"], "pronto200 não precisa de espera adicional")

    def test_transporte_permanente_falha_no_teto_antes_de_autenticar(self):
        r, dados = self.executar("permanente52")
        self.assertNotEqual(r.returncode, 0)
        self.conferir_probes(dados)
        self.assertFalse(any(e["tipo"] == "login" for e in dados["eventos"]))
        self.assertLessEqual(dados["ms"], 90000)

    def test_HTTP503_permanente_falha_no_teto_antes_de_autenticar(self):
        r, dados = self.executar("permanente503")
        self.assertNotEqual(r.returncode, 0)
        self.conferir_probes(dados)
        self.assertFalse(any(e["tipo"] == "login" for e in dados["eventos"]))
        self.assertLessEqual(dados["ms"], 90000)

    def test_HTTP401_do_login_permanece_erro_sem_novas_tentativas(self):
        r, dados = self.executar("login401")
        self.assertNotEqual(r.returncode, 0)
        self.conferir_probes(dados)
        self.assertEqual([e["geracao"] for e in dados["eventos"] if e["tipo"] == "login"], [1, 3])

    def test_terceiro_up_sem_prontidao_nao_autentica_e_tem_seu_proprio_teto(self):
        r, dados = self.executar("terceiro503")
        self.assertNotEqual(r.returncode, 0)
        self.conferir_probes(dados)
        self.assertEqual([e["geracao"] for e in dados["eventos"] if e["tipo"] == "login"], [1])
        terceiro = next(e for e in dados["eventos"] if e["tipo"] == "up" and e["geracao"] == 3)
        self.assertGreater(terceiro["ms"], 0, "os ups anteriores já consumiram tempo")
        self.assertEqual(dados["ms"] - terceiro["ms"], 90000)


if __name__ == "__main__":
    unittest.main()
