# Spec de Design — Estender Cohere Clean ao Painel Interno e Página Pública

**Data:** 2026-12-02  
**Branch:** `feat/painel-cohere-clean`  
**Base:** `DESIGN.md` e `PRODUCT.md` (introduzidos no PR #491)

## 1. Objetivo e Escopo

Estender a direção visual **Cohere Clean (sem pedras)** (`Fraunces` + Adobe `Source Sans 3`, paleta OKLCH verde floresta em claro e escuro, zero azul/índigo, superfícies limpas e pesos `400`/`600`) para todas as telas internas do painel e para a página pública de status ([status.html](../../../internal/httpapi/templates/status.html)), preservando a arquitetura densa de operação e os contratos atuais de API, rotas e acessibilidade.

**Fora de escopo:** alterações em `web/public/favicon.svg`, `deploy/coolify/`, backend de domínio/banco ou mudanças de contrato da API.

## 2. Decisões Fechadas (`/grill-me`)

1. **Nível de transformação:** alinhamento estrutural e polimento Cohere Clean — zerar violações de `DESIGN.md`, padronizar `Esqueleto`/`EstadoVazio`/formulários/avisos e alinhar `status.html`, mantendo os fluxos e contratos atuais.
2. **Acentos laterais de 4 px (`border-l-4`):** remover `border-l-4` de todos os cartões, avisos e faixas (`PaginaIncidentes`, `PedidoDeTransferencia`, `PreviaDaPagina`, `status.html`), usando borda uniforme de 1 px + superfície limpa ou tintada + `Selo`/ícone. Manter `acento-fora` e `acento-degradado` (`inset 4px 0 0`) apenas nas linhas de problema de `TabelaDeMonitores`.
3. **Estados vazios e carregamento:** unificar todos os carregamentos no primitivo `web/src/components/ui/esqueleto.tsx` e usar `web/src/components/ui/estado-vazio.tsx` nos estados vazios de nível de tela (`Painel`, `Incidentes`, `Canais`, `Status Pages`, `Membros` quando aplicável, `NaoEncontrada`, `SemPermissao`), mantendo texto discreto (`text-suave`) em sub-blocos internos (checks, headers, eventos/incidentes dentro do detalhe).
4. **Página pública (`status.html`) e `PreviaDaPagina`:** paridade completa Cohere Clean — faixa sem `border-left: 4px` (fundo tintado 100 + ícone SVG inline + texto 700), cartões `.s>li` com sombra nível 1 no claro (sem sombra no escuro), `/favicon-stillon.svg` + `img-src 'self'` na CSP de `publicpage.go`, `::selection`, `font-weight: 600` em `.h strong`, e emblema verde discreto do StillOn no rodapé mantendo o texto `"Monitorado pelo StillOn"`.

## 3. Referências e Base de Design

- **Mobbin:** `incident.io` (*System status* e *Status page* — cartões com borda uniforme 1 px sem `border-l-4`, ícone de estado limpo e rodapé discreto com marca), `PlanetScale` e `Render` (*Account settings* — seções planas com `divide-y`, sem cartões aninhados, zona destrutiva isolada).
- **shadcn/ui (`web/components.json`):** `@shadcn/alert`, `@shadcn/empty`, `@shadcn/skeleton` adaptados aos tokens OKLCH do projeto.
- **Guias de engenharia visual:** `impeccable` (`craft-floor.md` e `operate.md`) e `emil-design-eng` (`transition-colors duration-150`, feedback de pressão em botões, zero `transition: all`).

## 4. Abordagens Consideradas (`brainstorming`)

- **Abordagem A (Escolhida):** 1 PR coeso em duas fases — Fundação compartilhada & Shell sequencial primeiro, depois 3 frentes paralelas no `/swarm` (`operacao`, `gestao`, `publica`) em `workspace: "inherit"` com arquivos disjuntos. Trade-off: PR único (~35 arquivos), porém evita misturar estilos em produção e consome apenas 1 rodada completa de CI.
- **Abordagem B (Descartada):** 3 PRs sequenciais fatiados. Consumiria ~3× o orçamento de GitHub Actions e deixaria telas temporariamente desalinhadas em produção.
- **Abordagem C (Descartada):** pacote cirúrgico mínimo só de violações estritas. Deixaria de fora micro-interações, uniformidade de `EstadoDaConsulta` e remoção de esqueletos duplicados.

## 5. Critérios de Aceitação

- Zero ocorrências de `border-l-4`/`border-r-4` em `web/src/` (garantido por `web/src/sistema.test.ts`) e zero `border-left` em `status.html`.
- Zero cartões aninhados com borda (`FormularioAlvo`, `SessoesAtivas`, `PaginaStatusPage` + `PreviaDaPagina`).
- `<strong>` fixado em `font-weight: 600` (apenas pesos `400` e `600`).
- Todos os alvos interativos `>= 44 px` sem sobreposição (`SecaoDiscord`, `MolduraLegal`).
- Paridade Cohere Clean em `status.html` dentro do teto `< 16 KB` texto puro e `< 10 KB` gzip, com `TestPublicPageColorsAreAccessible` e `TestPublicPageUsesThePanelTokens` verdes.
- `impeccable detect`, `typecheck`, `lint`, `build`, `vitest run`, `go build/vet`, `make test` e auditoria visual/a11y desktop (`1280x800`) + mobile (`390x844`) em claro e escuro 100% verdes sem `skip`.
