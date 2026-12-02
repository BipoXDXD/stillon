import { FolderPlus } from 'lucide-react'
import { useState } from 'react'
import { Titulo } from '@/components/Titulo'
import { Botao } from '@/components/ui/botao'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { DialogoNovoProjeto } from './DialogoNovoProjeto'

// A raiz de quem não participa de nenhum projeto (nunca teve, ou foi tirado
// do único que via). "Nenhum projeto", e não "o primeiro": a pessoa pode já
// ter tido algum. Nada aqui consulta recurso; o foco volta ao botão quando o
// diálogo fecha sem criar.
export function SemProjetos() {
  const [criando, setCriando] = useState(false)
  return (
    <>
      <EstadoVazio
        icone={<FolderPlus className="size-6" />}
        titulo={<Titulo aba="Nenhum projeto">Nenhum projeto</Titulo>}
        descricao="Alvos, canais e status pages ficam dentro de um projeto. Crie um para continuar."
        acao={<Botao onClick={() => setCriando(true)}>Criar projeto</Botao>}
      />
      <DialogoNovoProjeto aberto={criando} aoFechar={() => setCriando(false)} substituir />
    </>
  )
}
