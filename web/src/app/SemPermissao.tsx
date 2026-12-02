import { ShieldAlert } from 'lucide-react'
import { Link } from 'react-router'
import { Titulo } from '@/components/Titulo'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { rotuloDoPapel } from '@/features/membros/rotulos'
import { usePrefixoDoProjeto, useProjeto } from './projeto'

// Quem chega pela URL a uma tela que o papel não permite (cadastrar ou editar
// um monitor sem edit_monitors): o formulário nem monta, porque o envio só
// daria 403. A tela diz o papel e a quem pedir a mudança (H9: o erro diz como
// sair).
export function SemPermissao() {
  const prefixo = usePrefixoDoProjeto()
  const { nome, papel } = useProjeto()
  return (
    <EstadoVazio
      icone={<ShieldAlert className="size-6" />}
      titulo={<Titulo aba="Sem permissão">Sem permissão</Titulo>}
      descricao={`Seu papel em ${nome} é ${rotuloDoPapel(papel)}, que não cadastra nem edita monitores.`}
      acao={
        <div className="space-y-4">
          <p className="text-sm text-suave">Para mudar o papel, fale com um Administrador do projeto.</p>
          <Link to={`${prefixo}/`} className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
            Voltar ao painel
          </Link>
        </div>
      }
    />
  )
}
