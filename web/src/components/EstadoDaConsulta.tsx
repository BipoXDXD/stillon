import type { UseQueryResult } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useSemRede } from '@/lib/api/consultas'
import { naoEncontrado } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import { dataHora } from '@/lib/format'
import { BotaoQueSome, TITULO_DA_TELA } from './ui/botao'

// O esqueleto da spec §4: blocos no lugar do conteúdo, nunca um spinner
// solto. A animação para com prefers-reduced-motion (motion-reduce, e a regra
// global do index.css); o leitor de tela ouve "Carregando…".
export function Esqueleto({ linhas = 3 }: { linhas?: number }) {
  return (
    <div aria-busy="true" className="space-y-3">
      <span className="sr-only">Carregando…</span>
      {Array.from({ length: linhas }, (_, i) => (
        <div
          key={i}
          aria-hidden="true"
          className="h-16 animate-pulse rounded-padrao bg-painel motion-reduce:animate-none"
        />
      ))}
    </div>
  )
}

// Carregando / erro / conteúdo, igual em toda tela. Uma consulta que já tem
// dados e falha num poll de fundo continua mostrando os dados, com o aviso
// de que estão velhos: esconder o painel inteiro por um 502 de passagem
// seria pior do que mostrar o que se sabia há 15 segundos. O 404 não: ele é
// a resposta certa, e não uma falha de passagem.
export function EstadoDaConsulta<T>({
  consulta,
  esqueleto,
  refeitaNoAviso = false,
  mensagemDoErro,
  children,
}: {
  consulta: Pick<UseQueryResult<T>, 'data' | 'error' | 'isPending' | 'refetch' | 'dataUpdatedAt'>
  // O esqueleto que imita a tela; sem ele, blocos genéricos.
  esqueleto?: ReactNode
  // Outro aviso da tela já tem o botão que refaz esta consulta: aqui, só o erro.
  refeitaNoAviso?: boolean
  // O texto da falha sem dados da tela, no lugar do genérico (o 404 continua
  // com o dele).
  mensagemDoErro?: string
  children: (dados: T) => ReactNode
}) {
  const semRede = useSemRede()
  if (consulta.isPending) {
    // Sem rede, a consulta fica pausada e o esqueleto não terminaria.
    if (semRede) return <p className="rounded-padrao border border-borda p-4 text-sm">Esta tela carrega quando a conexão voltar.</p>
    return esqueleto ?? <Esqueleto />
  }
  const tentar = !refeitaNoAviso && (
    <BotaoQueSome tipo="secundario" tamanho="pequeno" reserva={TITULO_DA_TELA} onClick={() => void consulta.refetch()}>
      Tentar de novo
    </BotaoQueSome>
  )
  // 404 é terminal: o que estava na tela não existe mais, e mostrá-lo como
  // "dados velhos" diria que ele ainda existe.
  if (consulta.data === undefined || naoEncontrado(consulta.error)) {
    return (
      <div role="alert" className="space-y-2 rounded-padrao border border-perigo p-4">
        <p>{(!naoEncontrado(consulta.error) && mensagemDoErro) || mensagemDe(consulta.error)}</p>
        {tentar}
      </div>
    )
  }
  return (
    <>
      {consulta.error && (
        // <output>: a região de status (role implícito), anunciada sem o foco
        // sair do lugar. Só conteúdo de frase dentro dela, daí o <span>.
        <output className="flex flex-wrap items-center gap-3 rounded-padrao border border-borda p-3 text-sm">
          <span>
            Não foi possível atualizar agora ({mensagemDe(consulta.error)}). Mostrando os dados de{' '}
            {dataHora(new Date(consulta.dataUpdatedAt).toISOString())}.
          </span>
          {tentar}
        </output>
      )}
      {children(consulta.data)}
    </>
  )
}
