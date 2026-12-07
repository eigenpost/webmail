package compose

import (
	"fmt"

	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// MaxContentIDLength bounds an inline attachment's Content-ID.
const MaxContentIDLength = 250

// RecipientProblem returns the field and reason of the first to, cc or
// bcc entry that is not one address, bare or with a display name, or ""
// when all are. Checked before anything is composed or saved, so a draft
// is never stored with a recipient it cannot read back.
func RecipientProblem(to, cc, bcc []string) (field, reason string) {
	for _, list := range []struct {
		name  string
		items []string
	}{{"to", to}, {"cc", cc}, {"bcc", bcc}} {
		for i, s := range list.items {
			if _, err := smtp.ParseRecipient(s); err != nil {
				field = fmt.Sprintf("%s[%d]", list.name, i)
				return field, field + " is not a valid address"
			}
		}
	}
	return "", ""
}

// ContentIDProblem reports why id cannot be an inline part's Content-ID,
// or "" when it can: 1-250 printable ASCII characters without "<", ">" or
// a space. The reason reads after the field's name.
func ContentIDProblem(id string) string {
	if id == "" || len(id) > MaxContentIDLength {
		return "must be 1-250 characters"
	}
	for _, c := range []byte(id) {
		if c <= ' ' || c > '~' || c == '<' || c == '>' {
			return "must be printable ASCII without <, > or spaces"
		}
	}
	return ""
}
