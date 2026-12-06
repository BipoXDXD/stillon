package targets

import (
	"testing"
	"time"
)

func TestCalcularJanelasSLA(t *testing.T) {
	brasilia := time.FixedZone("BRT", -3*3600)
	// 09:25 BRT = 12:25 UTC
	agora := time.Date(2026, 9, 22, 9, 25, 30, 0, brasilia)

	j, err := calcularJanelasSLA(agora)
	if err != nil {
		t.Fatalf("calcularJanelasSLA erro = %v", err)
	}

	horaUTC := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	if !j.janela.Hora().Equal(horaUTC) || j.janela.Hora().Location() != time.UTC {
		t.Errorf("hora = %v, queria %v UTC", j.janela.Hora(), horaUTC)
	}
	if !j.since24h.Equal(horaUTC.Add(-24 * time.Hour)) {
		t.Errorf("since24h = %v, queria %v", j.since24h, horaUTC.Add(-24*time.Hour))
	}
	if !j.since7d.Equal(horaUTC.Add(-7 * 24 * time.Hour)) {
		t.Errorf("since7d = %v, queria %v", j.since7d, horaUTC.Add(-7*24*time.Hour))
	}
	if !j.since30d.Equal(horaUTC.Add(-30 * 24 * time.Hour)) {
		t.Errorf("since30d = %v, queria %v", j.since30d, horaUTC.Add(-30*24*time.Hour))
	}
	if !j.janela.Ate().Equal(horaUTC.Add(time.Hour)) {
		t.Errorf("until = %v, queria %v", j.janela.Ate(), horaUTC.Add(time.Hour))
	}
}
