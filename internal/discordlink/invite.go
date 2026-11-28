package discordlink

import (
	"errors"
	"net/url"
	"strings"
)

// InviteURL é o convite do servidor do Discord que o painel mostra. Só nasce
// de ParseInviteURL: o valor zero é o convite ausente.
type InviteURL struct{ raw string }

// String devolve o convite normalizado (host em minúsculas).
func (u InviteURL) String() string { return u.raw }

// tamanhoMaximoDoCodigo folga sobre os códigos e as URLs personalizadas do
// Discord; o limite só impede um link absurdo no painel.
const tamanhoMaximoDoCodigo = 64

// ParseInviteURL aceita só https://discord.gg/<código> e
// https://discord.com/invite/<código>: host exato, sem credenciais, porta,
// query ou fragmento, e um código de letras, dígitos e hífen. Nenhum modo
// local relaxa a regra. Os erros dizem o motivo e nunca repetem o valor.
func ParseInviteURL(raw string) (InviteURL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return InviteURL{}, erroDeConvite("não é uma URL")
	}
	if u.Scheme != "https" {
		return InviteURL{}, erroDeConvite("precisa ser https")
	}
	if u.User != nil {
		return InviteURL{}, erroDeConvite("não pode trazer credenciais")
	}
	if strings.ContainsAny(raw, "?#") {
		return InviteURL{}, erroDeConvite("não pode trazer query nem fragmento")
	}
	if u.Port() != "" {
		return InviteURL{}, erroDeConvite("não pode trazer porta")
	}
	host := strings.ToLower(u.Hostname())
	var prefixo string
	switch host {
	case "discord.gg":
		prefixo = "/"
	case "discord.com":
		prefixo = "/invite/"
	default:
		return InviteURL{}, erroDeConvite("o host precisa ser discord.gg ou discord.com")
	}
	// Sem o prefixo, o resto do caminho começa com "/", que codigoValido
	// recusa: discord.com/<código> não passa por um convite.
	codigo := strings.TrimPrefix(u.EscapedPath(), prefixo)
	if !codigoValido(codigo) {
		return InviteURL{}, erroDeConvite("o caminho precisa ser /<código> em discord.gg ou /invite/<código> em discord.com")
	}
	return InviteURL{raw: "https://" + host + prefixo + codigo}, nil
}

func codigoValido(c string) bool {
	if c == "" || len(c) > tamanhoMaximoDoCodigo {
		return false
	}
	for _, r := range c {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func erroDeConvite(motivo string) error {
	return errors.New("discordlink: convite do Discord inválido: " + motivo)
}
