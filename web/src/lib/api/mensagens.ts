import { plural } from '@/lib/format'
import { ApiError } from './http'

// Tradução de vocabulário fechado para texto. Nada do que o servidor manda
// além do code (e do trace_id) aparece na tela: a message do envelope é
// genérica de propósito (spec §9.1), e a tela sabe dizer melhor.

const porCodigo: Record<string, string> = {
  network: 'Sem conexão com o servidor. Confira a rede e tente de novo.',
  unexpected: 'O servidor respondeu algo inesperado.',
  internal_error: 'Erro interno do servidor.',
  unavailable: 'Serviço indisponível no momento.',
  rate_limited: 'Muitas requisições. Aguarde um minuto e tente de novo.',
  payload_too_large: 'Os dados enviados são grandes demais.',
  not_found: 'Não encontrado.',
  // O 405 da API vem no envelope, com código próprio.
  method_not_allowed: 'O servidor não aceita esta operação. O painel pode estar desatualizado: recarregue a página.',
  // Diz o porquê (decisoes.md, "Sem permissão e modo leitura").
  forbidden: 'Seu papel neste projeto não permite esta ação.',
  unauthorized: 'Sua sessão terminou. Entre de novo.',
  invalid_session: 'Sua sessão terminou. Entre de novo.',
  invalid_credentials: 'E-mail ou senha incorretos.',
  validation_failed: 'Confira os campos destacados.',
  // Sem o número: os tetos variam com o plano do titular, e o código de erro
  // não traz o valor.
  target_limit_reached: 'Limite de alvos da conta atingido.',
  content_rule_host_limit_reached: 'Limite de regras de conteúdo para este host atingido.',
  heartbeat_limit_reached: 'Limite de heartbeats da conta atingido.',
  channel_limit_reached: 'Limite de canais deste projeto atingido.',
  maintenance_limit_reached: 'Limite de manutenções ativas ou agendadas deste projeto atingido.',
  project_limit_reached: 'Limite de projetos atingido.',
  // A exclusão de conta (PR 6.3).
  account_deletion_blocked: 'Transfira a titularidade ou remova os membros dos projetos compartilhados antes de excluir a conta.',
  operator_account: 'A conta do operador não pode ser excluída pela API.',
  // A vinculação com o Discord.
  discord_already_linked: 'Esta conta já está vinculada a uma conta do Discord.',
  discord_link_active: 'Desvincule a conta do Discord e aguarde a remoção antes de excluir a conta.',
  channel_not_pending: 'O canal não está mais aguardando verificação.',
  delivery_failed: 'Não conseguimos entregar a mensagem de teste. Confira o endereço.',
  status_page_exists: 'Este projeto já tem uma status page.',
  slug_taken: 'Este endereço já está em uso.',
  // O 409 do PATCH num heartbeat de agendamento que esta versão não lê.
  schedule_unsupported: 'Este agendamento não pode ser editado nesta versão.',
  // O cadastro público (PR 3). O 403 de criar recurso com o e-mail ainda não
  // confirmado; o Turnstile recusado no siteverify; o token de conta
  // inexistente, usado ou vencido.
  email_not_verified: 'Confirme seu e-mail para criar recursos. Use o link que enviamos ou peça outro.',
  turnstile_failed: 'A verificação de segurança falhou. Faça a verificação de novo e envie.',
  token_invalid: 'Link inválido ou vencido. Peça outro.',
  // A equipe (PR 4), com os textos da T12. member_limit_reached é o de quem
  // convida; quem recebe a titularidade vê outro (PedidoDeTransferencia).
  titular_protected: 'O titular não pode sair nem perder o papel de Administrador. Transfira a titularidade antes.',
  member_limit_reached: 'Todas as vagas da equipe estão em uso. Convites pendentes também ocupam vaga.',
  already_member: 'Esta pessoa já faz parte da equipe.',
  invitation_other_account: 'Este convite foi enviado para outro e-mail. Saia e entre com a conta desse e-mail.',
  titular_transfer_target:
    'A titularidade só pode ir para um Administrador deste projeto. O Projeto padrão não é transferível.',
  api_key_limit_reached: 'Limite de chaves de API deste projeto atingido.',
}

function duracao(segundos: number): string {
  if (segundos <= 1) return '1 segundo'
  if (segundos < 60) return `${segundos} segundos`
  const minutos = Math.ceil(segundos / 60)
  return plural(minutos, 'minuto', 'minutos')
}

export function mensagemDe(e: unknown): string {
  if (e instanceof ApiError) {
    // O servidor disse quanto esperar: a tela repete.
    if (e.code === 'rate_limited' && e.retryAfter !== null) {
      return `Muitas tentativas. Aguarde ${duracao(e.retryAfter)} e tente de novo.`
    }
    const base = porCodigo[e.code] ?? 'Não foi possível concluir.'
    // O trace_id liga a tela ao log do servidor (spec §9.1).
    if ((e.code === 'internal_error' || e.code === 'unexpected') && e.traceId) {
      return `${base} Código para suporte: ${e.traceId}.`
    }
    return base
  }
  return 'Algo deu errado no painel.'
}

const porMotivo: Record<string, string> = {
  required: 'Obrigatório.',
  invalid: 'Valor inválido.',
  out_of_range: 'Fora do intervalo permitido.',
  too_long: 'Longo demais.',
  too_short: 'Curto demais.',
  forbidden: 'Não permitido.',
  unavailable: 'Indisponível neste servidor.',
}

export const CARACTERE_INVISIVEL = 'Tem um caractere que não pode ser mostrado'

// O erro da caixa de aceite do cadastro, igual no cliente e no servidor.
export const MARQUE_O_ACEITE = 'Marque para aceitar os Termos de Uso e a Política de Privacidade.'
// A config do cadastro traz outra versão dos termos que a deste painel: o
// painel em cache é de antes da mudança.
export const TERMOS_DESATUALIZADOS = 'Os termos mudaram. Recarregue a página para ler a versão nova antes de criar a conta.'

export const LIMITE_DA_REGRA = 'Até 256 caracteres.'
export const CONTROLE_NA_REGRA = 'Sem tab, quebra de linha ou outro caractere de controle.'

// Mensagens específicas por campo, quando o motivo sozinho diz pouco.
const porCampo: Record<string, Record<string, string>> = {
  url: {
    forbidden: 'Endereços internos (localhost, redes privadas) não podem ser monitorados.',
    invalid: 'Use uma URL http:// ou https:// completa.',
  },
  dns_record_type: {
    required: 'Escolha o tipo de registro DNS.',
    invalid: 'Tipo de registro DNS inválido.',
    forbidden: 'Só se aplica a monitores DNS.',
  },
  dns_expected: {
    too_long: 'Até 255 caracteres.',
    invalid: 'Sem caracteres de controle.',
    forbidden: 'Só se aplica a monitores DNS.',
  },
  headers: { forbidden: 'Há um header controlado pelo monitor (Host, Content-Length…).' },
  tags: {
    invalid: 'Use letras, números, hífen e sublinhado, separados por vírgula.',
    too_long: 'Cada tag tem até 24 caracteres.',
    out_of_range: 'Até 8 tags.',
  },
  routing_tags: {
    invalid: 'Use letras, números, hífen e sublinhado, separados por vírgula.',
    too_long: 'Cada tag tem até 24 caracteres.',
    out_of_range: 'Até 50 tags.',
  },
  description: { invalid: `${CARACTERE_INVISIVEL}.`, out_of_range: 'No máximo 10000 caracteres.' },
  period_sec: { out_of_range: 'Entre 1 minuto e 365 dias.' },
  grace_sec: { out_of_range: 'Entre 30 segundos e 365 dias.' },
  expr: { invalid: 'Use os cinco campos, com um disparo que exista: 0 3 * * *. Domingo é 0 ou SUN, não 7; de sexta a domingo, 5,6,0.' },
  timezone: { invalid: 'Use um fuso IANA, como America/Sao_Paulo.' },
  timeout_ms: { out_of_range: 'Entre 1000 e 30000 ms, e menor que 90% do intervalo.' },
  interval_sec: { out_of_range: 'Entre 30 segundos e 1 dia.' },
  tls_warn_days: { invalid: 'Escolha 7, 14 ou 30 dias.' },
  kind: { unavailable: 'O envio de e-mail não está configurado neste servidor.' },
  email: { invalid: 'E-mail inválido.' },
  slug: { invalid: 'De 3 a 40 caracteres: letras minúsculas, números e hífens, sem hífen nas pontas.' },
  password: { too_short: 'Mínimo de 15 caracteres.', too_long: 'Máximo de 128 caracteres.' },
  new_password: { too_short: 'Mínimo de 15 caracteres.', too_long: 'Máximo de 128 caracteres.' },
  // O aceite do cadastro. outdated: os termos mudaram com a página aberta, e só
  // recarregar traz o versao.json novo.
  accepted_terms_version: {
    required: MARQUE_O_ACEITE,
    outdated: 'Os termos mudaram depois que esta página abriu. Recarregue a página, leia a versão nova e marque de novo.',
  },
  role: { invalid: 'Escolha um papel.' },
  user_id: { invalid: 'Escolha um Administrador do projeto.' },
  content_rule: { forbidden: 'Para verificar o conteúdo, use GET ou POST e tire os headers Accept-Encoding e Range.' },
  'content_rule.value': { too_long: LIMITE_DA_REGRA, invalid: CONTROLE_NA_REGRA },
  'content_rule.json_pointer': {
    too_long: LIMITE_DA_REGRA,
    invalid: 'Comece com /, como /status, sem tab ou quebra de linha. No ponteiro, escreva ~1 para uma barra e ~0 para um til.',
  },
  starts_at: { required: 'Informe o início da manutenção.' },
  ends_at: { required: 'Informe o fim da manutenção.', out_of_range: 'O fim precisa ser depois do início.' },
  scope: { invalid: 'Escolha um escopo válido.' },
  events: { required: 'Escolha ao menos um evento.', invalid: 'Há um evento inválido.' },
  target_ids: { required: 'Escolha ao menos um alvo.', invalid: 'Há um alvo inválido para este projeto.' },
  heartbeat_ids: { invalid: 'Há um heartbeat inválido para este projeto.' },
  message: { too_long: 'Até 2000 caracteres.', invalid: `${CARACTERE_INVISIVEL}.` },
  body: { required: 'Obrigatório.', too_long: 'Até 2000 caracteres.', invalid: `${CARACTERE_INVISIVEL}.` },
}

export function mensagemDoCampo(campo: string, motivo: string): string {
  const raiz = campo.replace(/\[\d+\].*$/, '')
  return porCampo[raiz]?.[motivo] ?? porMotivo[motivo] ?? 'Valor inválido.'
}

const urlInvalidaPorTipo: Record<'http' | 'tcp' | 'dns', string> = {
  http: 'Use uma URL http:// ou https:// completa.',
  tcp: 'Use um endereço tcp://host:porta válido (porta de 1 a 65535).',
  dns: 'Use um domínio dns://dominio válido, com ponto e sem porta ou caminho.',
}

export function mensagemDoCampoDoAlvo(kind: 'http' | 'tcp' | 'dns', campo: string, motivo: string): string {
  if (campo === 'url' && motivo === 'invalid') return urlInvalidaPorTipo[kind]
  return mensagemDoCampo(campo, motivo)
}

export function mensagemDaLinhaDaDescricao(linha: number): string {
  return `${CARACTERE_INVISIVEL} na linha ${linha}.`
}

// Os textos dos vocabulários do sondador e dos canais.
const tiposDeErro: Record<string, string> = {
  timeout: 'Tempo esgotado',
  dns: 'Falha de DNS',
  tls: 'Erro de TLS',
  conn_refused: 'Conexão recusada',
  http_status: 'Status HTTP inesperado',
  // Só sai com regra de conteúdo: o corpo passou do que o sondador lê.
  body_limit: 'Resposta grande demais para conferir o conteúdo',
  content_mismatch: 'Conteúdo diferente do esperado',
  content_encoding: 'Resposta comprimida num formato que o StillOn não lê',
  dns_mismatch: 'Registro DNS diferente do esperado',
  blocked: 'Destino bloqueado pela proteção de rede',
  heartbeat_late: 'Sem sinal no prazo',
  heartbeat_failed: 'A tarefa avisou falha',
}

export function textoDoErroDeCheck(kind: string | null, statusCode: number | null): string {
  if (!kind) return ''
  const base = tiposDeErro[kind] ?? 'Falha'
  return kind === 'http_status' && statusCode !== null ? `${base} (${statusCode})` : base
}

// A causa de um incidente para a tela. A coluna cause guarda o error_kind
// do check que abriu o incidente; vazia (um dado antigo), vira uma frase, e
// não um espaço em branco entre dois "·".
export function textoDaCausa(cause: string): string {
  return textoDoErroDeCheck(cause, null) || 'Causa não registrada'
}

const errosDeCanal: Record<string, string> = {
  timeout: 'Tempo esgotado',
  network: 'Falha de rede',
  rate_limited: 'O destino limitou os envios (429)',
  rejected: 'O destino recusou',
  server_error: 'Erro no destino (5xx)',
  invalid_channel: 'Canal inválido (o webhook foi apagado?)',
  unknown: 'Erro desconhecido',
}

export function textoDoErroDeCanal(motivo: string): string {
  return errosDeCanal[motivo] ?? 'Erro desconhecido'
}

const statusAtualizacao: Record<string, string> = {
  investigating: 'Investigando',
  identified: 'Identificado',
  monitoring: 'Monitorando',
  resolved: 'Resolvido',
  scheduled: 'Agendada',
  in_progress: 'Em andamento',
  completed: 'Concluída',
}

export function textoDaAtualizacao(status: string): string {
  return statusAtualizacao[status] ?? 'Atualização'
}
