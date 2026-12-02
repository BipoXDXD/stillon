import { Compass } from 'lucide-react'
import { Link } from 'react-router'
import { Titulo } from '@/components/Titulo'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { useProjetoSeHouver } from './projeto'

// Dentro de um projeto, a volta é ao painel dele; fora (a conta, ou um
// projeto que não é da pessoa), à raiz, que escolhe o projeto.
export function NaoEncontrada() {
  const projeto = useProjetoSeHouver()
  const painel = projeto ? `/projects/${encodeURIComponent(projeto.id)}/` : '/'
  return (
    <EstadoVazio
      icone={<Compass className="size-6" />}
      titulo={
        <Titulo aba="Página não encontrada" semProjeto>
          Página não encontrada
        </Titulo>
      }
      descricao="O endereço acessado não existe ou você não tem mais acesso a este recurso."
      acao={
        <Link to={painel} className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
          Voltar ao painel
        </Link>
      }
    />
  )
}
