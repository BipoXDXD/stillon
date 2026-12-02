# Sistema Visual — Cohere Clean (sem pedras)

Direção adotada na Jornada de Entrada e nos tokens centrais do StillOn.

## Identidade e Direção

- **Estilo:** **Cohere Clean (sem pedras)** — cartão centralizado limpo (`max-w-[27rem]`), respiro generoso sobre fundo quase branco (`claro`) ou obsidiana (`escuro`), zero texturas artificiais ou objetos 3D decorativos.
- **Marca:** emblema circular verde floresta calmo com pulso (`Activity`) + wordmark `StillOn` em `Fraunces`.
- **Zero azul/índigo:** cor primária e anéis de foco usam verde floresta (`hue 156` em OKLCH).

## Tipografia

- **Títulos e marca (`--font-display`):** `Fraunces` (variável `100 900`, subconjunto latino + setas em `/fonts/fraunces-latin.woff2`).
- **Interface, formulários e dados (`--font-sans`):** Adobe `Source Sans 3` (variável `200 900`, subconjunto latino + setas em `/fonts/source-sans-3-latin.woff2`), com `font-variant-numeric: tabular-nums`.
- **Pesos permitidos:** `400` (padrão) e `600` (`font-semibold`).

## Cores (OKLCH, `web/src/tokens.test.ts`)

- **Claro:** fundo `oklch(0.975 0.004 135)`, superfície `oklch(1 0 0)`, painel `oklch(0.945 0.006 135)`, texto `oklch(0.2 0.012 145)`, primária `oklch(0.39 0.065 156)`.
- **Escuro:** fundo `oklch(0.175 0.007 150)`, superfície `oklch(0.225 0.008 150)`, superfície elevada `oklch(0.26 0.009 150)`, painel `oklch(0.145 0.006 150)`, primária `oklch(0.76 0.095 156)`.
- **Contraste:** todos os textos `>= 4.5:1`; componentes de UI, foco e bordas de controle `>= 3.0:1`.

## Layout, Ritmo e Regras de Ofício

- **Escala de espaçamento (`sistema.test.ts`):** múltiplos estritos `0, 1, 2, 3, 4, 6, 8, 12, 16`.
- **Raio único:** `rounded-padrao` (`0.5rem`) e `rounded-full` em pílulas/emblemas.
- **Campos agrupados no login:** entradas unidas por borda simples (`.grupo-de-campos`) sem ocultar o contorno de `:focus-visible`.
- **Proibições:** nada de eyebrows/kickers acima de `<h1>`, nada de cartões aninhados com borda, nada de `border-l-4` em avisos, nada de emojis como ícones e todos os controles clicáveis com alvo de toque `>= 44 px`.
