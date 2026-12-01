import { AlertDialog, Dialog } from 'radix-ui'
import { useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react'
import { Botao } from './botao'

// Dialog e AlertDialog do Radix. Os dois travam a rolagem da página com o
// react-remove-scroll, que injeta um <style>: é o nonce de src/lib/nonce.ts
// que o deixa passar pela CSP.

const sobreposicao = 'fixed inset-0 z-40 bg-sobreposicao'
// inset-x-4 + mx-auto + max-w-lg centra a caixa com 16 px de folga no
// celular, sem valor arbitrário de largura.
const caixa =
  'fixed inset-x-4 top-1/2 z-50 mx-auto max-h-[90vh] max-w-lg -translate-y-1/2 space-y-4 overflow-y-auto rounded-padrao border border-borda bg-superficie-elevada p-4 sombra-nivel-2 sm:p-6'

// O foco volta a quem abriu. O Radix devolve o foco ao seu Trigger, mas aqui
// o diálogo abre por `aberto`, sem Trigger: sem isto, o foco caía no <body>
// ao fechar (Cancelar, Esc, erro). O elemento focado é guardado quando
// `aberto` vira true, num efeito de layout: roda antes do FocusScope do
// Radix (um useEffect do conteúdo) tirar o foco de lá.
//
// Quem abriu pode ter sumido com a ação (o "Apagar" da linha apagada): aí o
// foco vai à reserva do chamador, ou ao <h1> da tela (o Titulo, com
// tabIndex -1), e não ao <body>, onde o leitor de tela se perde.
export type Reserva = RefObject<HTMLElement | null>

function useFocoDeVolta(aberto: boolean, reserva?: Reserva) {
  const gatilho = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    if (aberto && document.activeElement instanceof HTMLElement && document.activeElement !== document.body) {
      gatilho.current = document.activeElement
    }
  }, [aberto])
  return (e: Event) => {
    const destino = [gatilho.current, reserva?.current, document.querySelector<HTMLElement>('main h1')].find(
      (el) => el?.isConnected,
    )
    if (!destino) return
    e.preventDefault()
    destino.focus()
  }
}

// travado: Esc e o clique fora não fecham. Para o passo que exige uma ação
// explícita antes de sair (os códigos de recuperação, que não aparecem de
// novo).
export function Dialogo({
  aberto,
  aoMudar,
  titulo,
  descricao,
  travado = false,
  reserva,
  focoInicial,
  children,
}: {
  aberto: boolean
  aoMudar: (v: boolean) => void
  titulo: string
  descricao?: string
  travado?: boolean
  reserva?: Reserva
  focoInicial?: Reserva
  children: ReactNode
}) {
  const segurar = (e: Event) => {
    if (travado) e.preventDefault()
  }
  const devolverFoco = useFocoDeVolta(aberto, reserva)
  return (
    <Dialog.Root open={aberto} onOpenChange={aoMudar}>
      <Dialog.Portal>
        <Dialog.Overlay className={sobreposicao} />
        <Dialog.Content
          className={caixa}
          onEscapeKeyDown={segurar}
          onPointerDownOutside={segurar}
          onCloseAutoFocus={devolverFoco}
          onOpenAutoFocus={(e) => {
            if (focoInicial?.current) {
              e.preventDefault()
              focoInicial.current.focus()
            }
          }}
        >
          <Dialog.Title className="text-lg font-semibold">{titulo}</Dialog.Title>
          {descricao ? (
            <Dialog.Description className="text-sm text-suave">{descricao}</Dialog.Description>
          ) : (
            <Dialog.Description className="sr-only">{titulo}</Dialog.Description>
          )}
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

// Confirmação de ação destrutiva. O foco começa em "Cancelar" (padrão do
// AlertDialog), e Esc cancela. Com `ocupado` (a ação em curso), nada fecha o
// diálogo: Cancelar fica desabilitado e Esc é ignorado.
export function Confirmar({
  aberto,
  aoMudar,
  titulo,
  descricao,
  acao,
  aoConfirmar,
  ocupado,
  reserva,
}: {
  aberto: boolean
  aoMudar: (v: boolean) => void
  titulo: string
  descricao: ReactNode
  acao: string
  aoConfirmar: () => void
  ocupado?: boolean
  reserva?: Reserva
}) {
  const devolverFoco = useFocoDeVolta(aberto, reserva)
  return (
    <AlertDialog.Root
      open={aberto}
      onOpenChange={(v) => {
        if (v || !ocupado) aoMudar(v)
      }}
    >
      <AlertDialog.Portal>
        <AlertDialog.Overlay className={sobreposicao} />
        <AlertDialog.Content className={caixa} onCloseAutoFocus={devolverFoco}>
          <AlertDialog.Title className="text-lg font-semibold">{titulo}</AlertDialog.Title>
          <AlertDialog.Description className="text-sm text-suave">{descricao}</AlertDialog.Description>
          <div className="flex justify-end gap-2">
            <AlertDialog.Cancel asChild>
              <Botao tipo="secundario" disabled={ocupado}>
                Cancelar
              </Botao>
            </AlertDialog.Cancel>
            <Botao
              tipo="perigo"
              disabled={ocupado}
              onClick={(e) => {
                e.preventDefault()
                aoConfirmar()
              }}
            >
              {acao}
            </Botao>
          </div>
        </AlertDialog.Content>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  )
}
