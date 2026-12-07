/// <reference types="node" />
import { readdirSync, readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// Fitness function do sistema visual do redesign (DI 2 a 4): espaçamento só
// na escala 4/8/12/16/24/32/48/64 (classes 1, 2, 3, 4, 6, 8, 12, 16), um raio
// (rounded-padrao) e pílulas (rounded-full), pesos 400 e 600, sombras só de
// dois níveis (sombra-nivel-1 e -2) e cor só por token. Todo o src entra no
// sistema, menos os testes e os ajudantes de teste (src/test/): um arquivo
// novo entra sozinho.
// O teste é o arquivo terminado em .test.ts(x): um "Tela.test.helpers.tsx" ou
// uma pasta "x.test.d" não saem da lista em silêncio. Os ajudantes de teste
// moram em src/test/, a única pasta fora do sistema.
const ehTeste = (nome: string) => /\.test\.tsx?$/.test(nome)
const entraNoSistema = (nome: string) => /\.(?:tsx?|jsx?|mts)$/.test(nome) && !ehTeste(nome) && !nome.startsWith('test/')

const ARQUIVOS_NO_SISTEMA = readdirSync('src', { recursive: true, encoding: 'utf8' })
  .filter(entraNoSistema)
  .map((nome) => `src/${nome}`)
  .sort()

const ESCALA = new Set(['0', 'auto', '1', '2', '3', '4', '6', '8', '12', '16'])
const ESPACO = String.raw`(?:p[xytrblse]?|m[xytrblse]?|gap(?:-[xy])?|space-[xy])`
const CORES_DO_TAILWIND =
  'black|white|slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose'

type Regra = { nome: string; padrao: RegExp; aceita?: (achado: RegExpExecArray) => boolean }

const REGRAS: Regra[] = [
  {
    nome: 'espaçamento fora da escala',
    // O valor começa por minúscula ou dígito: as classes do Tailwind nunca
    // começam por maiúscula, e assim o locale 'pt-BR' não vira "pt-BR" de espaço.
    padrao: new RegExp(String.raw`(?<![\w-])-?${ESPACO}-([a-z\d.][\w.]*)(?![\w./-])`, 'g'),
    aceita: (a) =>
      ESCALA.has(a[1] ?? '') ||
      // O pt-br da opção language do Turnstile também coincide com pt-*.
      (a[0] === 'pt-br' && /\blanguage:\s*['"]$/.test(a.input.slice(0, a.index))),
  },
  {
    nome: 'valor arbitrário de espaço, fonte, raio, sombra ou cor',
    padrao: new RegExp(
      String.raw`(?<![\w-])-?(?:${ESPACO}|text|font|leading|rounded(?:-[a-z]{1,2})?|shadow|bg|border|ring|outline|fill|stroke|accent)-(?:\[[^\]]*\]|\(--[^)]*\))`,
      'g',
    ),
  },
  {
    nome: 'raio fora do sistema',
    padrao: /(?<![\w-])rounded(?:-\w+)*(?![\w-])/g,
    aceita: (a) => a[0] === 'rounded-padrao' || a[0] === 'rounded-full',
  },
  { nome: 'peso fora de 400 e 600', padrao: /(?<![\w-])font-(?:thin|extralight|light|medium|bold|extrabold|black)(?![\w-])/g },
  { nome: 'sombra do Tailwind', padrao: /(?<![\w-])(?:drop-)?shadow(?:-(?:[\w-]+|\[[^\]]*\]|\(--[^)]*\)))?(?![\w-])/g },
  {
    nome: 'borda lateral de acento em cartão/aviso',
    padrao: /(?<![\w-])border-[lr]-[248](?![\w-])/g,
  },
  {
    nome: 'cor fora dos tokens',
    padrao: new RegExp(String.raw`(?<![\w-])(?:bg|text|border|ring|outline|fill|stroke|accent)-(?:${CORES_DO_TAILWIND})(?:-\d+)?(?![\w-])`, 'g'),
  },
  { nome: 'tamanho de fonte fora da escala', padrao: /(?<![\w-])text-[5-9]xl(?![\w-])/g },
]

function violacoes(codigo: string): string[] {
  return REGRAS.flatMap((r) =>
    Array.from(codigo.matchAll(r.padrao))
      .filter((achado) => !r.aceita?.(achado))
      .map((achado) => `${r.nome}: ${achado[0]}`),
  )
}

describe('o detector do sistema', () => {
  it.each([
    'p-5',
    'space-y-1.5',
    'py-0.5',
    'text-[0.65rem]',
    'px-[13px]',
    'rounded-md',
    'focus:rounded',
    'font-bold',
    'font-medium',
    'font-[500]',
    'leading-[1.1]',
    'shadow-lg',
    'shadow',
    'drop-shadow',
    'drop-shadow-lg',
    'p-(--x)',
    'm-(--x)',
    'gap-(--x)',
    'rounded-(--x)',
    'text-(--cor)',
    'bg-(--cor)',
    'shadow-(--s)',
    'border-(--x)',
    'ring-(--x)',
    'border-l-4',
    'border-r-2',
    'bg-black/60',
    'text-6xl',
    'bg-red-500',
    'text-gray-500',
    'border-blue-200',
    'ring-indigo-400',
    'bg-red-500/50',
  ])(
    'reprova %s',
    (classe) => {
      expect(violacoes(`className="${classe}"`)).not.toEqual([])
    },
  )

  it.each(['p-4', 'gap-6', 'mx-auto', '-mt-2', 'lg:py-12', 'rounded-padrao', 'rounded-full', 'font-semibold', 'sombra-nivel-1', 'bg-fora-100', 'text-3xl', 'min-h-11', 'size-11', 'max-w-[100rem]'])(
    'aceita %s',
    (classe) => {
      expect(violacoes(`className="${classe}"`)).toEqual([])
    },
  )

  it("aceita o locale 'pt-BR' fora de classe", () => {
    expect(violacoes(`new Intl.DateTimeFormat('pt-BR', { hour: '2-digit' })`)).toEqual([])
  })
})

describe('a lista do sistema', () => {
  it.each(['features/x/Tela.tsx', 'lib/x.ts', 'lib/x.mts', 'lib/x.js', 'features/x/Tela.jsx', 'features/x/Tela.test.helpers.tsx', 'features/x/Tela.test.fixtures.ts', 'features/x.test.d/T.tsx'])(
    'entra %s',
    (nome) => {
      expect(entraNoSistema(nome)).toBe(true)
    },
  )

  it.each(['features/x/Tela.test.tsx', 'lib/x.test.ts', 'test/fixtures.ts', 'test/renderizar.tsx', 'index.css'])('fica fora %s', (nome) => {
    expect(entraNoSistema(nome)).toBe(false)
  })

  it('cobre as telas e os componentes', () => {
    expect(ARQUIVOS_NO_SISTEMA).toEqual(
      expect.arrayContaining([
        'src/app/Layout.tsx',
        'src/components/ui/botao.tsx',
        'src/features/painel/PaginaPainel.tsx',
        'src/features/incidentes/PaginaIncidentes.tsx',
        'src/features/alvos/PaginaDetalhe.tsx',
        'src/features/canais/PaginaCanais.tsx',
        'src/features/login/PaginaLogin.tsx',
      ]),
    )
    expect(ARQUIVOS_NO_SISTEMA.some((a) => ehTeste(a) || a.startsWith('src/test/'))).toBe(false)
  })
})

describe.each(ARQUIVOS_NO_SISTEMA)('%s', (arquivo) => {
  it('segue o sistema visual (escala, raio, pesos, sombras e tokens)', () => {
    expect(violacoes(readFileSync(arquivo, 'utf8'))).toEqual([])
  })
})

// O contrato do index.css que os PRs seguintes usam.
describe('o index.css publica a escala e os utilitários', () => {
  const css = readFileSync('src/index.css', 'utf8')
  it.each([
    '--text-meta: 0.8125rem;',
    '--text-3xl: 1.75rem;',
    '--radius-padrao: 0.5rem;',
    '@utility sombra-nivel-1 {',
    '@utility sombra-nivel-2 {',
    '@utility sombra-interna {',
    '@utility rotulo-de-grupo {',
  ])('%s', (trecho) => {
    expect(css).toContain(trecho)
  })
})

// O vermelho sólido é só do botão que confirma uma ação destrutiva; em toda
// linha de lista, ele grita mais que o problema que a tela quer mostrar.
// Cada uso de tipo="perigo" está contado por arquivo; um "Apagar" vermelho
// numa linha de lista muda a contagem. Os dois usos: o Confirmar do diálogo
// e o envio do Desativar 2FA, que já é o passo de confirmação, dentro do
// diálogo.
describe('vermelho sólido só na confirmação', () => {
  const PERIGO = /tipo="perigo"|tipo=\{[^}]*'perigo'/g
  const USOS_PERMITIDOS = {
    'src/components/ui/dialogo.tsx': 1,
    'src/features/configuracoes/DesativarTotp.tsx': 1,
    'src/features/configuracoes/ExclusaoDeConta.tsx': 1,
    'src/features/membros/ExclusaoDeProjeto.tsx': 1,
  }

  it('tipo="perigo" aparece só nos diálogos de confirmação', () => {
    const usos: Record<string, number> = {}
    for (const nome of readdirSync('src', { recursive: true, encoding: 'utf8' })) {
      if (!nome.endsWith('.tsx') || ehTeste(nome)) continue
      const arquivo = `src/${nome}`
      const total = (readFileSync(arquivo, 'utf8').match(PERIGO) ?? []).length
      if (total > 0) usos[arquivo] = total
    }
    expect(usos).toEqual(USOS_PERMITIDOS)
  })
})

// Regras de manutenção da parte 1: o CSS legado de tela sai com o PR que a
// redesenha. Estas regras têm especificidade maior que uma classe e venceriam
// o padding do estiloDeCartao com 20 px, fora da escala.
describe('CSS legado removido pelo PR 6', () => {
  const css = readFileSync('src/index.css', 'utf8')
  it.each(['#conteudo > form', 'main > section:not('])('o index.css não tem mais %s', (seletor) => {
    expect(css).not.toContain(seletor)
  })
})

// Bloco 2, item 6: o que flutua acima do cartão (sombra de nível 2: diálogo,
// aviso, tooltip) fica na superfície elevada, que no escuro é mais clara que
// o cartão. No login e nas telas públicas de conta, o cartão é a própria tela.
// Sabotagem: voltar o diálogo para bg-superficie.
describe('o que flutua fica na superfície elevada', () => {
  const TELAS_PUBLICAS = new Set([
    'src/features/login/PaginaLogin.tsx',
    'src/features/conta/comum.tsx',
  ])
  const classesDoCartaoPublico = 'space-y-6 rounded-padrao border border-borda bg-superficie p-6 sombra-nivel-2 sm:p-8'
  const classesComSombra2 = (codigo: string) =>
    Array.from(codigo.matchAll(/['"`]([^'"`]*\bsombra-nivel-2\b[^'"`]*)['"`]/g), (m) => m[1] ?? '')

  it('toda classe com sombra-nivel-2 usa bg-superficie-elevada', () => {
    const achados = ARQUIVOS_NO_SISTEMA.flatMap((arquivo) =>
      classesComSombra2(readFileSync(arquivo, 'utf8'))
        .filter((classes) => !(TELAS_PUBLICAS.has(arquivo) && classes === classesDoCartaoPublico))
        .filter((classes) => !/\bbg-superficie-elevada\b/.test(classes))
        .map((classes) => `${arquivo}: ${classes}`),
    )
    expect(achados).toEqual([])
  })

  it('a regra acha os três que flutuam', () => {
    const arquivos = ARQUIVOS_NO_SISTEMA.filter((a) => classesComSombra2(readFileSync(a, 'utf8')).length > 0)
    expect(arquivos).toEqual(
      expect.arrayContaining(['src/components/ui/dialogo.tsx', 'src/components/ui/avisos.tsx', 'src/features/alvos/GraficoDeLatencia.tsx']),
    )
  })
})
