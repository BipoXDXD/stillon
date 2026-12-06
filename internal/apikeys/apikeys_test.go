package apikeys

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

func TestIsAPIKeyToken(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"stillon_pk_abc123", true},
		{"stillon_pk_", true},
		{"eyJhbGciOiJIUzI1NiJ9.payload.sig", false},
		{"", false},
		{"Bearer stillon_pk_abc", false},
	}
	for _, tc := range cases {
		if got := IsAPIKeyToken(tc.raw); got != tc.want {
			t.Errorf("IsAPIKeyToken(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestParseScope(t *testing.T) {
	if sc, ok := ParseScope("read"); !ok || sc != ScopeRead {
		t.Fatalf("ParseScope(read) = (%q, %v)", sc, ok)
	}
	if sc, ok := ParseScope("write"); !ok || sc != ScopeWrite {
		t.Fatalf("ParseScope(write) = (%q, %v)", sc, ok)
	}
	for _, bad := range []string{"", "admin", "READ", "owner"} {
		if _, ok := ParseScope(bad); ok {
			t.Errorf("ParseScope(%q) deveria recusar", bad)
		}
	}
}

func TestCreateValidation(t *testing.T) {
	svc := NewService(nil, clock.NewFake(time.Now().UTC()))
	sc := tenancy.ProjectScope{UserID: uuid.New(), ProjectID: uuid.New(), Role: tenancy.RoleOwner}

	cases := []struct {
		name      string
		keyName   string
		scope     string
		wantField string
		wantWhy   string
	}{
		{"nome vazio", "   ", "read", "name", ReasonRequired},
		{"nome longo", strings.Repeat("a", 101), "read", "name", ReasonTooLong},
		{"nome com invisível", "chave\u200b", "read", "name", ReasonInvalid},
		{"escopo vazio", "CI", " ", "scope", ReasonRequired},
		{"escopo inválido", "CI", "admin", "scope", ReasonInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := svc.Create(context.Background(), sc, tc.keyName, tc.scope)
			var verr *ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("esperava ValidationError, veio %v", err)
			}
			var matched bool
			for _, f := range verr.Fields {
				if f.Field == tc.wantField && f.Reason == tc.wantWhy {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("campos = %+v, queria {%s %s}", verr.Fields, tc.wantField, tc.wantWhy)
			}
		})
	}
}

func TestAuthenticateRejectsMalformedWithoutDB(t *testing.T) {
	svc := NewService(nil, clock.NewFake(time.Now().UTC()))
	for _, bad := range []string{
		"",
		"not-a-key",
		"stillon_pk_",
		"stillon_pk_!!!",
		"stillon_pk_AAAA", // decoded length != 32
	} {
		_, err := svc.Authenticate(context.Background(), bad)
		if !errors.Is(err, ErrInvalidToken) {
			t.Errorf("Authenticate(%q) = %v, queria ErrInvalidToken", bad, err)
		}
	}
}
