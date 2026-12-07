package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

const resendEndpoint = "https://api.resend.com/emails"

// Resend envia e-mail pela API do Resend (spec §3.3). A chave é do operador
// (RESEND_API_KEY), não do usuário: o canal de e-mail guarda só o endereço.
type Resend struct {
	client   *http.Client
	endpoint string
	apiKey   crypto.Secret
	from     string
}

// NewResend usa o cliente do safedial. O host é fixo e confiável; o
// cliente guardado não bloqueia nada legítimo e evita um segundo cliente
// sem guarda no processo.
func NewResend(apiKey crypto.Secret, from string) *Resend {
	return NewResendComEndpoint(apiKey, from, resendEndpoint, safedial.NewClient(0))
}

// NewResendComEndpoint troca o endpoint e o cliente, para os testes que
// rodam o processo inteiro com um Resend falso em httptest (o safedial
// recusa o loopback). Produção usa NewResend.
func NewResendComEndpoint(apiKey crypto.Secret, from, endpoint string, client *http.Client) *Resend {
	return &Resend{client: client, endpoint: endpoint, apiKey: apiKey, from: from}
}

func (*Resend) Kind() Kind { return KindEmail }

// Send manda o alerta com Idempotency-Key = id da notificação. O Resend
// guarda a chave por 24h: uma retentativa depois de um timeout em que o
// e-mail JÁ saiu não gera um segundo e-mail.
func (r *Resend) Send(ctx context.Context, dest crypto.Secret, ev Event) error {
	assunto, corpo := mensagem(ev)
	return r.post(ctx, dest, assunto, corpo, "notification/"+ev.NotificationID.String())
}

// SendVerification manda o link de verificação (spec §5.8). Não leva
// Idempotency-Key: cada envio tem um token novo, então o corpo muda. A conta
// só serve às cotas (contaemail), não ao transporte.
func (r *Resend) SendVerification(ctx context.Context, _ uuid.UUID, dest crypto.Secret, link string) error {
	corpo := "Alguém cadastrou este endereço para receber alertas do StillOn.\n\n" +
		"Para confirmar, abra o link abaixo em até 24 horas:\n" + link + "\n\n" +
		"Se não foi você, ignore esta mensagem: sem a confirmação, nenhum alerta é enviado.\n"
	return r.post(ctx, dest, "[StillOn] Confirme este endereço", corpo, "")
}

// SendAccount manda um e-mail de conta (confirmação, redefinição de senha)
// pelo remetente desta instância: a fiação monta uma instância própria com o
// remetente de conta. A Idempotency-Key é nova a cada chamada: cada envio
// leva um token novo, e a chave só protege a própria requisição.
func (r *Resend) SendAccount(ctx context.Context, to crypto.Secret, subject, body string) error {
	return r.post(ctx, to, subject, body, "account/"+uuid.NewString())
}

// SendTOTPLocked avisa o dono que o segundo fator foi bloqueado por códigos
// errados. O texto não traz código, IP nem horário exato: só o que
// o dono precisa para agir. chave é a Idempotency-Key do bloqueio.
// O booleano indica um endereço que falhou na validação local.
func (r *Resend) SendTOTPLocked(ctx context.Context, email string, permanente bool, chave string) (destinoInvalido bool, err error) {
	destino, err := mail.ParseAddress(email)
	if err != nil || destino.Name != "" || destino.Address != email {
		return true, errors.New("destino do aviso inválido")
	}
	corpo := "O segundo fator da sua conta no StillOn foi bloqueado depois de vários códigos errados seguidos.\n\n" +
		"O código só é pedido depois da senha certa. Se não foi você, troque a senha agora.\n"
	if permanente {
		corpo += "\nO bloqueio não vence sozinho: só o comando stillon user reset-2fa, rodado no servidor, o libera.\n"
	} else {
		corpo += "\nO bloqueio vence sozinho, e cada novo bloqueio dura o dobro do anterior.\n"
	}
	return false, r.post(ctx, crypto.Secret(email), "[StillOn] Segundo fator bloqueado", corpo, chave)
}

// SendStatusPageConfirmation envia o link de confirmação double opt-in para
// um assinante de status page.
func (r *Resend) SendStatusPageConfirmation(ctx context.Context, to crypto.Secret, pageTitle, confirmLink string) error {
	corpo := "Você pediu para receber atualizações de status de \"" + pageTitle + "\" no StillOn.\n\n" +
		"Para confirmar sua inscrição, abra o endereço abaixo e clique em Confirmar (válido por 24 horas):\n" +
		confirmLink + "\n\n" +
		"Se não foi você, ignore este e-mail: nenhuma mensagem será enviada sem confirmação.\n"
	return r.post(ctx, to, "["+pageTitle+"] Confirme sua assinatura", corpo, "")
}

// SendStatusPageUpdate envia uma notificação de status page para um assinante
// confirmado com cabeçalhos RFC 8058 One-Click List-Unsubscribe.
func (r *Resend) SendStatusPageUpdate(ctx context.Context, to crypto.Secret, subject, body, unsubURL, idempotencyKey string) error {
	corpo := body + "\n\n---\nCancelar assinatura: " + unsubURL + "\n"
	headers := map[string]string{
		"List-Unsubscribe":      "<" + unsubURL + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}
	return r.postComCabecalhos(ctx, to, subject, corpo, idempotencyKey, headers)
}

type resendPayload struct {
	From    string            `json:"from"`
	To      []string          `json:"to"`
	Subject string            `json:"subject"`
	Text    string            `json:"text"`
	Headers map[string]string `json:"headers,omitempty"`
}

func (r *Resend) post(ctx context.Context, dest crypto.Secret, assunto, corpo, chave string) error {
	return r.postComCabecalhos(ctx, dest, assunto, corpo, chave, nil)
}

func (r *Resend) postComCabecalhos(ctx context.Context, dest crypto.Secret, assunto, corpo, chave string, headers map[string]string) error {
	payload, err := json.Marshal(resendPayload{
		From: r.from, To: []string{string(dest.Reveal())}, Subject: assunto, Text: corpo, Headers: headers,
	})
	if err != nil {
		return &SendError{Reason: ReasonUnknown, Permanent: true}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(payload))
	if err != nil {
		return &SendError{Reason: ReasonUnknown, Permanent: true}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Authorization", "Bearer "+string(r.apiKey.Reveal()))
	if chave != "" {
		req.Header.Set("Idempotency-Key", chave)
	}

	resp, err := semSeguirRedirect(r.client).Do(req)
	if err != nil {
		return classificarErro(err)
	}
	defer drenar(resp)
	if resp.StatusCode == http.StatusConflict {
		return conflitoResend(resp)
	}
	return classificarResposta(resp)
}

// conflitoResend separa os dois 409 do Resend. concurrent_idempotent_requests
// é a mesma chave ainda em processamento, e vale repetir mais tarde;
// invalid_idempotent_request é a mesma chave com outro corpo, e repetir dá
// o mesmo 409. Um 409 que não se deixa ler (corpo que não decodifica ou
// nome desconhecido) é transitório: repetir com a mesma chave é seguro, e
// se ele era o de outro corpo volta igual até o teto de tentativas.
func conflitoResend(resp *http.Response) error {
	var corpo struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&corpo); err != nil {
		return &SendError{Reason: ReasonServerError}
	}
	switch corpo.Name {
	case "concurrent_idempotent_requests":
		return &SendError{Reason: ReasonRateLimited}
	case "invalid_idempotent_request":
		return &SendError{Reason: ReasonRejected, Permanent: true}
	default:
		return &SendError{Reason: ReasonServerError}
	}
}
