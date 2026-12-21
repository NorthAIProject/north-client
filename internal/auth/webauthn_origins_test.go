package auth

import (
	"io"
	"log/slog"
	"slices"
	"testing"
)

// Passkeys on a second public origin (rumosol.com beside kheprios.com) keep
// the RP ID: every passkey ever registered is scoped to it, so it never moves.
// Only the accepted page origins grow, through WEBAUTHN_RP_ORIGINS.
func TestPasskeysAcceptSeveralOriginsUnderOneRPID(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("listed origins, RP ID unchanged", func(t *testing.T) {
		t.Parallel()
		p := newPasskeyAuth(nil, ServiceOptions{
			WebAuthnRPID:      "kheprios.com",
			WebAuthnRPOrigins: []string{"https://kheprios.com", "https://rumosol.com"},
		}, "https://kheprios.com", log)
		if !p.enabled() {
			t.Fatal("passkeys disabled by a second origin")
		}
		if p.wa.Config.RPID != "kheprios.com" {
			t.Errorf("RP ID %q, want kheprios.com", p.wa.Config.RPID)
		}
		for _, origin := range []string{"https://kheprios.com", "https://rumosol.com"} {
			if !slices.Contains(p.wa.Config.RPOrigins, origin) {
				t.Errorf("RP origins %v do not include %s", p.wa.Config.RPOrigins, origin)
			}
		}
	})

	t.Run("unset is BASE_URL alone", func(t *testing.T) {
		t.Parallel()
		p := newPasskeyAuth(nil, ServiceOptions{WebAuthnRPID: "kheprios.com"}, "https://kheprios.com", log)
		if !p.enabled() {
			t.Fatal("passkeys disabled")
		}
		if got := p.wa.Config.RPOrigins; len(got) != 1 || got[0] != "https://kheprios.com" {
			t.Errorf("RP origins %v, want [https://kheprios.com]", got)
		}
	})
}
