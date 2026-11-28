import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { Campo, Entrada, Opcao } from '@/components/ui/campo'
import { Dialogo } from '@/components/ui/dialogo'
import { useChavesDoProjeto } from '@/lib/api/consultas'
import { errosDosCampos } from '@/lib/api/erros-de-campo'
import { mensagemDe } from '@/lib/api/mensagens'
import { podeConvidarComo, type PapelConhecido } from '@/lib/permissoes'
import { ErroNoDialogo, useEnvioUnico } from './comum'
import { ORDEM_DOS_PAPEIS, PAPEIS } from './rotulos'

const EMAIL_INVALIDO = 'Digite um e-mail válido, como nome@empresa.com.'

// O diálogo "Convidar para {projeto}". Os papéis oferecidos são os que quem
// convida pode dar (tenancy.AuthorizeInvite): o Gestor vê só Editor e Leitor.
// O erro do servidor (já na equipe, o teto) fica dentro do diálogo, que
// continua aberto com o e-mail digitado.
export function DialogoConvidar({ aberto, aoFechar }: { aberto: boolean; aoFechar: () => void }) {
  const { nome } = useProjeto()
  const envio = useEnvioUnico()
  return (
    <Dialogo
      aberto={aberto}
      aoMudar={(v) => {
        if (!v) aoFechar()
      }}
      titulo={`Convidar para ${nome}`}
      descricao="A pessoa recebe um link por e-mail, que vale por 7 dias. Para aceitar, ela entra no StillOn com esse e-mail."
      travado={envio.enviando}
    >
      <Formulario envio={envio} aoFechar={aoFechar} />
    </Dialogo>
  )
}

function Formulario({ envio, aoFechar }: { envio: ReturnType<typeof useEnvioUnico>; aoFechar: () => void }) {
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const { papel: meuPapel } = useProjeto()
  const opcoes = ORDEM_DOS_PAPEIS.filter((p) => podeConvidarComo(meuPapel, p))
  const [email, setEmail] = useState('')
  const [papel, setPapel] = useState<PapelConhecido>('member')
  const [erroDoEmail, setErroDoEmail] = useState<string | undefined>()
  const [erro, setErro] = useState<string | null>(null)

  const enviar = () =>
    envio.enviar(async () => {
      const limpo = email.trim()
      setErro(null)
      if (!/^[^\s@]+@[^\s@]+$/.test(limpo)) {
        setErroDoEmail(EMAIL_INVALIDO)
        return
      }
      setErroDoEmail(undefined)
      try {
        await api.convidar({ email: limpo, role: papel })
      } catch (e) {
        const [doEmail] = errosDosCampos(e, (fe) =>
          fe.field === 'email' ? { campo: 'email' as const, mensagem: EMAIL_INVALIDO } : undefined,
        )
        if (doEmail) setErroDoEmail(doEmail.mensagem)
        else setErro(mensagemDe(e))
        return
      }
      await qc.invalidateQueries({ queryKey: chave.convites })
      aoFechar()
      avisar(`Convite enviado para ${limpo}.`)
    })

  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        void enviar()
      }}
    >
      <ErroNoDialogo>{erro}</ErroNoDialogo>
      <Campo rotulo="E-mail" erro={erroDoEmail}>
        {(a) => <Entrada {...a} type="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} />}
      </Campo>
      <fieldset className="space-y-1">
        <legend className="text-sm font-semibold">Papel</legend>
        {opcoes.map((p) => (
          <Opcao key={p} name="papel" value={p} checked={papel === p} onChange={() => setPapel(p)} className="items-start py-2">
            <span>
              <span className="block font-semibold">{PAPEIS[p].rotulo}</span>
              <span className="block text-suave">{PAPEIS[p].descricao}</span>
            </span>
          </Opcao>
        ))}
      </fieldset>
      <div className="flex justify-end gap-2">
        <Botao
          tipo="secundario"
          aria-disabled={envio.enviando || undefined}
          onClick={() => {
            if (!envio.enviando) aoFechar()
          }}
        >
          Cancelar
        </Botao>
        <Botao type="submit" aria-disabled={envio.enviando || undefined}>
          {envio.enviando ? 'Enviando…' : 'Enviar convite'}
        </Botao>
      </div>
    </form>
  )
}
