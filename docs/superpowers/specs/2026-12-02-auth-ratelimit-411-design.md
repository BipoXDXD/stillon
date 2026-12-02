# Especificação — Confiabilidade de Autenticação e Limite Compartilhado (`Refs #411`)

**Data:** 2026-12-02  
**Branch:** `feat/painel-cohere-clean` (PR `#493`)  
**Issue relacionada:** `#411` (itens `u` e `v`)

## 1. Escopo Real Apurado na `main`

A varredura atual mostrou que parte dos itens `u` e `v` listados em `#411` já foi corrigida após 14/11:
- `TOTP.Confirm` (`internal/auth/totp.go`) já consulta `totp_confirmed_at IS NOT NULL` dentro da própria transação `tx` (sem segunda conexão do pool).
- `erroInterno` (`internal/httpapi/erros.go`) já trata `context.Canceled` com contexto cancelado em nível `slog.Info`.
- `RateLimitIPCompartilhado` (`internal/httpapi/middleware/ratelimit_compartilhado.go`) já recusa `aCada == 0` com `panic`.
- `ratelimit_internal_test.go` já usa `clock.NewFake` nos testes de varredura.

Restam dois blocos reais de código e uma decisão de invariante:

1. **Registro de falha no rehash de senha (`internal/httpapi/authhandlers.go`):**
   - Extrair `tentarRehash` / `tentarRehashCom` em `AuthHandlers` para registrar falhas tanto de `auth.HashPassword` (antes silenciadas) quanto de `h.users.RehashPassword`, sempre com `user_id` e `trace_id`, sem jamais expor senha ou hash.
   - Seguir o padrão de `erroInterno`: se `errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled)`, registrar em `slog.Info` (`"cliente desistiu"`); caso contrário, registrar em `slog.Error`.
   - Atualizar o comentário das linhas 71–73 de `authhandlers.go` para refletir a ordem real de `auth.CheckPassword`.

2. **Guarda de regra e log de cancelamento no limitador compartilhado (`internal/httpapi/middleware/ratelimit_compartilhado.go`):**
   - Em `orcamentosEmMemoria`, armazenar `(estado, aCada, rajada)` por nome de balde, validar `aCada > 0 && rajada > 0` e disparar `panic` imediato se o mesmo nome de balde for chamado com regra divergente.
   - Em `RateLimitIPCompartilhado` e `RateLimitUserCompartilhado`, rebaixar erro de `Gastar` para `slog.Info` quando `errors.Is(err, context.Canceled) && errors.Is(r.Context().Err(), context.Canceled)`, mantendo resposta `500` fechada e zero vazamento de endereço IP ou UUID.

3. **Invariante mantida por desenho (`internal/auth/user.go`):**
   - Manter `ReserveArgon2` antes de `t.Reserve` em `reservarEVerificar` para preservar a proteção contra bloqueio da conta por confirmações simultâneas com a senha correta (`teto <= 4 < LockThreshold`).

## 2. Abordagens Avaliadas

- **Regra divergente no balde em memória:** escolhida a **Opção 1 (pânico imediato na colisão de nome)** em vez de chave composta `(nome + taxa + rajada)`, porque no banco de dados (`Postgres`) a chave continua sendo apenas o nome do balde; falhar cedo em memória evita divergência silenciosa entre ambientes.
- **Testabilidade do rehash:** escolhido o helper injetável `tentarRehashCom(..., gerarHash)` em vez de tentar simular falhas de `Argon2id` ou banco apenas via integração lenta, permitindo testes determinísticos de unidade em `-race` para todos os ramos de erro e cancelamento.
- **Empilhamento:** empilhar na branch `feat/painel-cohere-clean` (PR `#493`) para integração única e economia de orçamento do CI.

## 3. Critérios de Aceitação

- Todos os novos testes em `internal/httpapi/auth_rehash_internal_test.go` e `internal/httpapi/middleware/ratelimit_compartilhado_test.go` validados com falha/sabotagem antes da aprovação final.
- `go vet ./...`, `make test </dev/null` (zero `skip`) e revisão independente (`Gemini 4 Hydrogen (High)`) aprovados.
- `web/public/favicon.svg` e `deploy/coolify/**` preservados 100% intactos.
