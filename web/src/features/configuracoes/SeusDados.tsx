import { useEffect, useRef, useState } from 'react'
import { useApi } from '@/app/contexto'
import { Botao } from '@/components/ui/botao'
import { ErroDoFormulario } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { mensagemDe } from '@/lib/api/mensagens'
import { cn } from '@/lib/utils'

export function BotaoExportarDados() {
  const api = useApi()
  const emVoo = useRef(false)
  const ativo = useRef(true)
  const [ocupado, setOcupado] = useState(false)
  const [erro, setErro] = useState<string | null>(null)
  const [concluido, setConcluido] = useState(false)
  useEffect(() => {
    ativo.current = true
    return () => { ativo.current = false }
  }, [])

  async function exportar() {
    if (emVoo.current) return
    emVoo.current = true
    setOcupado(true)
    setErro(null)
    setConcluido(false)
    try {
      const { arquivo, nome } = await api.exportarDados()
      if (!ativo.current) return
      const url = URL.createObjectURL(arquivo)
      const link = document.createElement('a')
      try {
        link.href = url
        link.download = nome
        document.body.append(link)
        link.click()
        setConcluido(true)
      } finally {
        link.remove()
        // O navegador pode começar a ler o Blob depois do clique. Mantém o
        // mesmo prazo dos downloads dos códigos de recuperação.
        window.setTimeout(() => URL.revokeObjectURL(url), 40_000)
      }
    } catch (err) {
      if (ativo.current && !(err instanceof DOMException && err.name === 'AbortError')) setErro(mensagemDe(err))
    } finally {
      emVoo.current = false
      if (ativo.current) setOcupado(false)
    }
  }

  return (
    <div className="space-y-3">
      <Botao tipo="secundario" aria-disabled={ocupado || undefined} onClick={() => void exportar()}>
        {ocupado ? 'Preparando exportação…' : 'Exportar meus dados'}
      </Botao>
      {ocupado && <output className="block text-sm text-suave">A exportação pode levar alguns minutos. Aguarde nesta tela.</output>}
      {concluido && <output className="block text-sm">Arquivo exportado.</output>}
      <ErroDoFormulario>{erro}</ErroDoFormulario>
    </div>
  )
}

export function SeusDados() {
  return (
    <section aria-labelledby="t-seus-dados" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 id="t-seus-dados" className="text-xl">Seus dados</h2>
      <p className="text-sm text-suave">Baixe um arquivo JSON com os dados da sua conta e dos projetos em que você é Administrador. Guarde o arquivo em um lugar seguro.</p>
      <BotaoExportarDados />
    </section>
  )
}
