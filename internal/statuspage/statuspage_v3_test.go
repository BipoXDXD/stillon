package statuspage

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/notify"
)

func TestValidateGroupName(t *testing.T) {
	a, b := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	in := Input{
		Slug:  "empresa",
		Title: "Status",
		Items: []Item{
			{TargetID: a, DisplayName: "API", GroupName: "  Core  "},
			{TargetID: b, DisplayName: "Site", GroupName: ""},
		},
	}
	if err := validate(&in); err != nil {
		t.Fatalf("group_name válido recusado: %v", err)
	}
	if in.Items[0].GroupName != "Core" {
		t.Errorf("GroupName = %q, queria %q", in.Items[0].GroupName, "Core")
	}

	inTooLong := Input{
		Slug:  "empresa",
		Title: "Status",
		Items: []Item{{TargetID: a, DisplayName: "API", GroupName: strings.Repeat("á", 61)}},
	}
	verr := validate(&inTooLong)
	if verr == nil || len(verr.Fields) != 1 || verr.Fields[0] != (FieldError{Field: "items[0].group_name", Reason: ReasonTooLong}) {
		t.Errorf("group_name longo = %+v, queria items[0].group_name too_long", verr)
	}

	inInvis := Input{
		Slug:  "empresa",
		Title: "Status",
		Items: []Item{{TargetID: a, DisplayName: "API", GroupName: "Core\u202e"}},
	}
	verr = validate(&inInvis)
	if verr == nil || len(verr.Fields) != 1 || verr.Fields[0] != (FieldError{Field: "items[0].group_name", Reason: ReasonInvalid}) {
		t.Errorf("group_name com bidi = %+v, queria items[0].group_name invalid", verr)
	}
}

func TestGroupItemsPreservesPositionOrder(t *testing.T) {
	items := []PublicItem{
		{Name: "API", GroupName: "Core", State: StateUp},
		{Name: "Checkout", GroupName: "Pagamentos", State: StateUp},
		{Name: "Auth", GroupName: "Core", State: StateDegraded},
		{Name: "Docs", GroupName: "", State: StateUp},
	}
	got := GroupItems(items)
	if len(got) != 3 {
		t.Fatalf("len(groups) = %d, queria 3: %+v", len(got), got)
	}
	if got[0].Name != "Core" || len(got[0].Items) != 2 || got[0].Items[0].Name != "API" || got[0].Items[1].Name != "Auth" {
		t.Errorf("grupo 0 = %+v", got[0])
	}
	if got[1].Name != "Pagamentos" || len(got[1].Items) != 1 || got[1].Items[0].Name != "Checkout" {
		t.Errorf("grupo 1 = %+v", got[1])
	}
	if got[2].Name != "" || len(got[2].Items) != 1 || got[2].Items[0].Name != "Docs" {
		t.Errorf("grupo 2 = %+v", got[2])
	}

	semGrupos := []PublicItem{{Name: "A"}, {Name: "B"}}
	gSem := GroupItems(semGrupos)
	if len(gSem) != 1 || gSem[0].Name != "" || !slices.Equal([]string{gSem[0].Items[0].Name, gSem[0].Items[1].Name}, []string{"A", "B"}) {
		t.Errorf("sem grupos = %+v", gSem)
	}

	if empty := GroupItems(nil); len(empty) != 0 {
		t.Errorf("vazio = %+v, queria vazio", empty)
	}
}

func TestSubscriberTokenRoundTrip(t *testing.T) {
	tok, hash, err := newSubscriberToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(hash) != 32 {
		t.Fatalf("hash len = %d, queria 32", len(hash))
	}
	parsed, ok := parseSubscriberTokenHash(tok)
	if !ok || !slices.Equal(parsed, hash) {
		t.Errorf("parseSubscriberTokenHash(%q) = %v, ok=%v; queria match", tok, parsed, ok)
	}
	if _, ok := parseSubscriberTokenHash("invalido"); ok {
		t.Error("token inválido foi aceito")
	}
}

func TestMotivoEnvioSanitizesErrors(t *testing.T) {
	if got := motivoEnvio(&notify.SendError{Reason: notify.ReasonRateLimited}); got != notify.ReasonRateLimited {
		t.Errorf("motivoEnvio(SendError) = %q, queria %q", got, notify.ReasonRateLimited)
	}
	if got := motivoEnvio(context.DeadlineExceeded); got != notify.ReasonTimeout {
		t.Errorf("motivoEnvio(DeadlineExceeded) = %q, queria %q", got, notify.ReasonTimeout)
	}
	if got := motivoEnvio(errors.New("raw provider body with victim@example.com")); got != notify.ReasonUnknown {
		t.Errorf("motivoEnvio(raw) = %q, queria %q", got, notify.ReasonUnknown)
	}
}
