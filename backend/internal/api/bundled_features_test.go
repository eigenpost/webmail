package api

import (
	"encoding/json"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// An account on a bundled server without ManageSieve has no filters or
// auto-reply, and says the server is why; others carry no reason.
func TestAccountFeaturesReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		summary auth.AccountSummary
		want    string
	}{
		{"password account", auth.AccountSummary{SignIn: auth.SignInPassword}, `{"filters":true,"autoReply":true}`},
		{"provider account", auth.AccountSummary{SignIn: auth.SignInGoogle}, `{"filters":false,"autoReply":false}`},
		{"bundled account", auth.AccountSummary{SignIn: auth.SignInPassword, NoServerSieve: true}, `{"filters":false,"autoReply":false,"reason":"server"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(toAccountSummaryResponse(tc.summary).Features)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("features = %s, want %s", got, tc.want)
			}
		})
	}
}
