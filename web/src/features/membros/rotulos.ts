import type { Papel } from '@/lib/api/schemas'
import type { PapelConhecido } from '@/lib/permissoes'

// Os rótulos aprovados dos papéis (D6-3), com a linha do que cada um pode. O
// e-mail do convite usa os mesmos, em minúsculas
// (rotulosDosPapeis em internal/account/emails.go).
export const PAPEIS: Record<PapelConhecido, { rotulo: string; descricao: string }> = {
  owner: { rotulo: 'Administrador', descricao: 'Tudo, inclusive equipe, papéis, nome e exclusão do projeto.' },
  manager: { rotulo: 'Gestor', descricao: 'Monitores, canais e status page. Convida editores e leitores.' },
  member: { rotulo: 'Editor', descricao: 'Cria e edita monitores e reconhece incidentes.' },
  viewer: { rotulo: 'Leitor', descricao: 'Vê tudo, sem alterar nada.' },
}

// Do mais ao menos poderoso: a ordem das opções nos diálogos.
export const ORDEM_DOS_PAPEIS: readonly PapelConhecido[] = ['owner', 'manager', 'member', 'viewer']

// Um papel de uma versão posterior do servidor aparece, sem nome inventado.
export function rotuloDoPapel(papel: Papel): string {
  return papel === 'desconhecido' ? 'Outro papel' : PAPEIS[papel].rotulo
}

// "você cria e edita monitores e reconhece incidentes": a linha do Editor e
// do Leitor no topo da Equipe ("Seu papel é Leitor: você vê tudo, …").
export const O_QUE_VOCE_PODE: Record<'member' | 'viewer', string> = {
  member: 'você cria e edita monitores e reconhece incidentes',
  viewer: 'você vê tudo, sem alterar nada',
}

export const SELO_DO_TITULAR = 'Titular'
export const NOME_DO_SELO_DO_TITULAR = 'Titular: os monitores do projeto contam na cota desta pessoa.'
export const SELO_DO_PENDENTE = 'Titularidade proposta'

const dataFmt = new Intl.DateTimeFormat('pt-BR', { dateStyle: 'medium' })

// "12 de nov. de 2026", no fuso do navegador.
export function dataPorExtenso(iso: string): string {
  return dataFmt.format(new Date(iso))
}

const diaFmt = new Intl.DateTimeFormat('pt-BR', { day: 'numeric', month: 'short' })

// "27 de nov.": o envio de um convite, que vale 7 dias.
export function diaPorExtenso(iso: string): string {
  return diaFmt.format(new Date(iso))
}

// O vencimento de um convite em dias de calendário do navegador: "vence
// hoje", "vence amanhã", "vence em 5 dias".
export function vencimento(iso: string, agora: Date): string {
  const dia = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate())
  const dias = Math.round((dia(new Date(iso)) - dia(agora)) / 86_400_000)
  if (dias <= 0) return 'vence hoje'
  if (dias === 1) return 'vence amanhã'
  return `vence em ${dias} dias`
}
