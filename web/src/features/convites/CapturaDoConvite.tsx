import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

// O token do convite entre o link do e-mail e o clique em "Aceitar convite".
// Ele atravessa o login (?next=/invite/accept) guardado na aba, nunca na URL:
// numa query, iria para o histórico, para os logs e para o Referer.
export const CHAVE_DO_CONVITE = 'stillon.convite'

// Sem sessionStorage (modo privado estrito, cota cheia, storage bloqueado), o
// token fica só aqui: vale até a página recarregar, e a tela avisa.
let naMemoria: string | null = null
let soNaMemoria = false

export function guardarConvite(token: string) {
  naMemoria = token
  try {
    sessionStorage.setItem(CHAVE_DO_CONVITE, token)
    soNaMemoria = false
  } catch {
    soNaMemoria = true
  }
}

export function lerConvite(): string | null {
  if (naMemoria !== null) return naMemoria
  try {
    return sessionStorage.getItem(CHAVE_DO_CONVITE)
  } catch {
    return null
  }
}

// O token só na memória: recarregar a página o perde.
export function conviteSoNaMemoria(): boolean {
  return soNaMemoria && naMemoria !== null
}

export function esquecerConvite() {
  naMemoria = null
  soNaMemoria = false
  try {
    sessionStorage.removeItem(CHAVE_DO_CONVITE)
  } catch {
    // Sem storage, não havia o que apagar.
  }
}

// /invite#token=…: fora da porta da sessão, para guardar o token antes do
// login. O replace troca a entrada do histórico: o fragmento some da barra
// (e do botão Voltar), e a pessoa segue para o aceite, que pede a sessão.
// Sem token no fragmento, segue do mesmo jeito: o aceite mostra o convite
// indisponível, ou o que já estava guardado.
export function CapturaDoConvite() {
  const local = useLocation()
  const navegar = useNavigate()
  const [token] = useState(() => new URLSearchParams(local.hash.slice(1)).get('token') || null)
  useEffect(() => {
    if (token) guardarConvite(token)
    void navegar('/invite/accept', { replace: true })
  }, [token, navegar])
  return null
}
