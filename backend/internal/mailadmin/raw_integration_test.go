//go:build integration

package mailadmin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// callRaw sends a call the client never makes, to prove the server refuses it.
func callRaw(ctx context.Context, jmapURL string, credential mailadmin.Credential, method string, params any) (int, string, string, error) {
	body, err := json.Marshal(map[string]any{
		"using":       []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"},
		"methodCalls": []any{[]any{method, params, "c1"}},
	})
	if err != nil {
		return 0, "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, jmapURL, bytes.NewReader(body))
	if err != nil {
		return 0, "", "", err
	}
	req.Header.Set("Authorization", mailadmin.CredentialHeader(credential))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	data, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); err == nil {
		err = closeErr
	}
	return res.StatusCode, method, string(data), err
}

func containsForbidden(answer string) bool {
	return strings.Contains(answer, `"forbidden"`)
}
