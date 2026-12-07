package api

import (
	"encoding/json"
	"testing"
)

// Stored names kept from before the rename: the address book's kind and the scripts' flag
// are in the API the clients read, and the provider sign-in cookie is held by browsers and
// bound into its sealed value.
func TestStoredNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, got, want string }{
		{"address book kind", ContactsInEigenpost, "imapio"},
		{"provider sign-in cookie", ProviderFlowCookie, "imapio_provider_flow"},
		{"provider sign-in sealing", string(providerFlowAD), "cookie:imapio_provider_flow"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	b, err := json.Marshal(scriptSummaryResponse{Name: "imapio", Eigenpost: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"imapio","active":false,"imapio":true}`; string(b) != want {
		t.Errorf("script summary = %s, want %s", b, want)
	}
}
