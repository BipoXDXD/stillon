# Ativação em Produção — Vinculação Discord D.4 (2026-12-07)

Relatório operacional da ativação real da vinculação de conta **Discord (D.4)** em <https://stillon.tech>, seguindo [`docs/deploy/vps.md`](../../deploy/vps.md) (seção *"Vinculação Discord"*). Nenhum segredo, token, senha ou identificador privado de conta foi registrado neste documento.

## 1. Linha do tempo de código e infraestrutura

- **[PR #523](https://github.com/BipoXDXD/stillon/pull/523) (`ed349fd3`):** sub-PR D.4 adicionando as seis variáveis `DISCORD_*` com default vazio (`${VAR:-}`) em `deploy/coolify/app.json` e provando boot saudável com Discord desligado (`TestManifestoDaArvoreSobeComDiscordDesligado`).
- **[PR #526](https://github.com/BipoXDXD/stillon/pull/526) (`95f9f236`):** fechamento do StillOn v4 na `main`, usado como novo commit fixado de infraestrutura no Passo 7.
- **[PR #527](https://github.com/BipoXDXD/stillon/pull/527) (`5212b29f`):** atualização de [`deploy/coolify/infra-fixada`](../../../deploy/coolify/infra-fixada) de `8743e97cbf4b760602a5d57fcc35672c803cedca` para `95f9f23621f736d00b46d214c751f2c0e73c33c7` após a publicação em produção.
  - Checks verdes na `main` (`5212b29f`): [CI `47956772618`](https://github.com/BipoXDXD/stillon/actions/runs/47956772618), [CodeQL `47956771803`](https://github.com/BipoXDXD/stillon/actions/runs/47956771803) e [Coolify release `47960295404`](https://github.com/BipoXDXD/stillon/actions/runs/47960295404).

## 2. Configuração do Discord e Coolify

- **Discord Developer Portal (app `StillOn`, ID `1578931485157625959`):**
  - Termos de Serviço (`https://stillon.tech/termos`) e Política de Privacidade (`https://stillon.tech/privacidade`) configurados;
  - Redirect OAuth2 de produção: `https://stillon.tech/api/v1/oauth/discord/callback`;
  - Privileged Gateway Intents mantidas desligadas;
  - Bot convidado para o servidor `StillOn` (`1556576702069477378`) apenas com **Manage Roles** (`268435456`);
  - Hierarquia validada pela API do Discord (`GET /api/v10/guilds/{guild_id}/roles`): cargo `StillOn` (`pos=2`, `manage_roles=True`) estritamente acima de `Verificado` (`1578930092057567382`, `pos=1`).
- **Coolify (`StillOn - Produção`):**
  - Cadastradas as seis variáveis `DISCORD_OAUTH_CLIENT_ID`, `DISCORD_OAUTH_CLIENT_SECRET`, `DISCORD_BOT_TOKEN`, `DISCORD_GUILD_ID`, `DISCORD_VERIFIED_ROLE_ID` e `DISCORD_INVITE_URL`, com os dois segredos bloqueados (**Lock** / mascarados) e sem definir `DISCORD_ALLOW_INSECURE_LOOPBACK`;
  - `Commit SHA` atualizado para `95f9f23621f736d00b46d214c751f2c0e73c33c7`, seguido de **Reload Compose** e **Redeploy** apenas do recurso do app (`stillon-db-1` preservado intacto).
- **Probes de produção após `5212b29f`:**
  - `GET https://stillon.tech/readyz` → `200`;
  - `GET https://stillon.tech/api/v1/me/discord` (sem sessão) → `401`;
  - Log de inicialização de `stillon-app-1` (`healthy`): `versao: "5212b29f0d54b12883928e1fa32820b7cde131a0"`, `discord_enabled: true`, `discord_allow_insecure_loopback: false`.

## 3. Prova real ponta a ponta no painel (`https://stillon.tech/settings`)

Executada com conta de teste do operador em produção:

1. **Vincular e conceder cargo:**
   - Clique em **Vincular Discord** → fluxo OAuth2 Authorization Code + PKCE S256 no Discord (`scope=identify`) → retorno para `https://stillon.tech/settings` com URL limpa (sem `code` ou `state`);
   - Acionamento de **Verificar participação** → UI exibiu **`Cargo confirmado`**;
   - Conferência direta via Discord Bot API (`GET /api/v10/guilds/1556576702069477378/members/{discord_id}`): cargo `1578930092057567382` (`Verificado`) presente em `roles`.
2. **Desvincular e remover cargo:**
   - Clique em **Desvincular Discord** → confirmação **Desvincular** → retorno da UI para **`Nenhuma conta Discord vinculada.`**;
   - Conferência direta via Discord Bot API: `roles=[]` (cargo `Verificado` removido com sucesso).

## 4. Prova descartável externa de PKCE S256 no Discord real

Executada fora do repositório e da imagem de produção com redirect temporário de loopback (`http://127.0.0.1:41927/callback`) e removida integralmente em seguida:

- **Caso A (`code_verifier` errado):** `POST /api/v10/oauth2/token` recusado pelo Discord com `HTTP 400` (`error=invalid_grant`, `Code challenge failed.`).
- **Caso B (`code_verifier` correspondente ao `code_challenge` S256):** `POST /api/v10/oauth2/token` aceito com `HTTP 200` (`token_type=Bearer`, `scope=identify`) e imediatamente revogado em `POST /api/v10/oauth2/token/revoke` (`HTTP 200`).
- **Limpeza confirmada:** redirect `http://127.0.0.1:41927/callback` removido no Discord Developer Portal (restando apenas `https://stillon.tech/api/v1/oauth/discord/callback`, verificado após recarregamento da página) e script temporário apagado.
