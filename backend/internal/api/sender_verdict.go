package api

import (
	"net/mail"
	"strings"
)

// SenderVerified reports whether the receiving server, named authservID, confirmed that mail really
// came from from's domain: dmarc=pass, or dkim=pass for that same domain. verdict is the server's own
// Authentication-Results (imap.MessageStructure.ServerVerdict); one with another name proves nothing.
func SenderVerified(verdict, authservID, from string) bool {
	if verdict == "" || authservID == "" {
		return false
	}
	address, err := mail.ParseAddress(from)
	if err != nil {
		return false
	}
	_, domain, _ := strings.Cut(strings.ToLower(address.Address), "@")
	id, results, _ := strings.Cut(verdict, ";")
	if !strings.EqualFold(strings.TrimSpace(strings.Fields(id + " ")[0]), authservID) {
		return false
	}
	for _, result := range strings.Split(results, ";") {
		fields := strings.Fields(strings.ToLower(result))
		if len(fields) == 0 {
			continue
		}
		method := fields[0]
		switch {
		case method == "dmarc=pass":
			if param(fields, "header.from") == domain {
				return true
			}
		case method == "dkim=pass":
			if param(fields, "header.d") == domain {
				return true
			}
		}
	}
	return false
}

func param(fields []string, name string) string {
	for _, f := range fields {
		if value, ok := strings.CutPrefix(f, name+"="); ok {
			return strings.Trim(value, `"`)
		}
	}
	return ""
}
