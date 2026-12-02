import { cva } from 'class-variance-authority'
import { Slot } from 'radix-ui'
import { useLayoutEffect, useRef, type ComponentProps, type RefObject } from 'react'
import { cn } from '@/lib/utils'

// Pirâmide de botões (spec do redesign): uma ação primária sólida por
// tela, secundárias com contorno, terciárias só em texto. O vermelho sólido
// (perigo) é só do botão que confirma uma ação destrutiva num diálogo; antes
// da confirmação, Apagar, Encerrar e Desativar são terciários
// (src/sistema.test.ts conta os usos). Todo tamanho tem 44 px de altura
// (alvo de toque, WCAG 2.5.5).
export type TipoDeBotao = 'primario' | 'secundario' | 'terciario' | 'perigo'
export type TamanhoDeBotao = 'normal' | 'pequeno' | 'icone'

const variantes = cva(
  'inline-flex min-h-11 items-center justify-center gap-2 rounded-padrao font-semibold whitespace-nowrap transition-[background-color,border-color,color,transform] duration-150 ease-out active:scale-[0.98] motion-reduce:active:scale-100 disabled:pointer-events-none disabled:opacity-60 aria-disabled:opacity-60',
  {
    variants: {
      tipo: {
        primario: 'bg-primaria text-primaria-texto hover:bg-primaria/90',
        secundario: 'border border-borda-controle bg-superficie text-texto hover:bg-painel',
        // Sublinhado (PUI): sem fundo nem borda, é o que diz "isto é clicável".
        // Com ícone (o "X" de dispensar, um "+") o ícone já diz, e o traço só
        // pesaria numa ação que é rebaixada de propósito.
        terciario: 'text-primaria underline underline-offset-4 hover:bg-primaria-100 has-[svg]:no-underline',
        perigo: 'bg-perigo text-perigo-texto hover:bg-perigo/90',
      } satisfies Record<TipoDeBotao, string>,
      tamanho: {
        normal: 'px-4 text-sm',
        pequeno: 'px-3 text-meta',
        // shrink-0: numa linha flex cheia (o cabeçalho a 1280 px, com o
        // seletor de projeto), o botão de ícone encolhia abaixo dos 44 px.
        icone: 'size-11 shrink-0 p-0',
      } satisfies Record<TamanhoDeBotao, string>,
    },
    defaultVariants: { tipo: 'primario', tamanho: 'normal' },
  },
)

export type PropsDoBotao = ComponentProps<'button'> & { tipo?: TipoDeBotao; tamanho?: TamanhoDeBotao; asChild?: boolean }

export function Botao({ className, tipo, tamanho, asChild = false, type, ...props }: PropsDoBotao) {
  const Comp = asChild ? Slot.Root : 'button'
  return (
    <Comp
      className={cn(variantes({ tipo, tamanho }), className)}
      type={asChild ? undefined : (type ?? 'button')}
      {...props}
    />
  )
}

// A reserva de quem não tem um elemento melhor por perto: o <h1> da tela ou,
// se ele só vem com os dados e eles ainda não chegaram, o <main>.
export const TITULO_DA_TELA: RefObject<HTMLElement | null> = {
  get current() {
    return document.querySelector<HTMLElement>('main h1') ?? document.querySelector<HTMLElement>('main')
  },
}

// Um elemento que some (com o próprio clique, ou quando os dados mudam) e
// tinha o foco: sem isto, o foco iria para o <body>. Se ele tinha o foco, o
// foco vai à reserva. O efeito de layout roda na desmontagem ANTES de o React
// tirar o elemento do DOM, com a ref ainda presa a ele. A reserva só é lida
// depois do commit, porque ela pode nascer nele (o <h1> que vem com os dados).
export function useReservaDeFoco(eu: RefObject<HTMLElement | null>, reserva: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const elemento = eu.current
    return () => {
      // A reserva é lida depois de propósito: é o elemento que está na tela
      // quando o commit termina.
      // oxlint-disable-next-line react-hooks/exhaustive-deps
      if (elemento && document.activeElement === elemento) queueMicrotask(() => reserva.current?.focus())
    }
  }, [eu, reserva])
}

export function BotaoQueSome({ reserva, ...props }: PropsDoBotao & { reserva: RefObject<HTMLElement | null> }) {
  const eu = useRef<HTMLButtonElement>(null)
  useReservaDeFoco(eu, reserva)
  return <Botao ref={eu} {...props} />
}
