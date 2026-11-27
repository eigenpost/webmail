package push

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/imapio/imapio/backend/internal/i18n"
	"github.com/imapio/imapio/backend/internal/live"
)

// Payload kinds.
const (
	KindArrived = "arrived"
	KindReauth  = "reauth"
)

// How much a person lets a notification show, as their notifyDetail
// preference stores it.
const (
	DetailFull   = "full"
	DetailSender = "sender"
	DetailNone   = "none"
)

// Payload is what the service worker receives. The worker has no
// translations, so the wording is final here.
type Payload struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Tag   string `json:"tag"`
	Badge int    `json:"badge"`
	// Open is the message a tap opens; null when there is no single one.
	Open *Open `json:"open"`
}

// Open names one message.
type Open struct {
	AccountID   string `json:"accountId"`
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity"`
}

// BuildArrived words an arrival as the person allows: detail is their
// notifyDetail preference, lang their language and badge the unseen total
// across their notified folders.
func BuildArrived(data live.ArrivedData, detail, lang string, badge int) ([]byte, error) {
	if len(data.Messages) == 0 {
		return nil, errors.New("push: an arrival without messages")
	}
	newest := data.Messages[0]
	count := max(data.Count, len(data.Messages))
	p := Payload{
		Kind:  KindArrived,
		Tag:   fmt.Sprintf("arrived:%s:%s", newest.AccountID, newest.Folder),
		Badge: badge,
	}
	if count > 1 {
		p.Title = i18n.T(lang, "push.newMessages", map[string]any{"count": count})
		if detail == DetailFull || !knownDetail(detail) {
			p.Body = senderLabel(newest.From)
		}
	} else {
		switch detail {
		case DetailSender:
			p.Title = senderLabel(newest.From)
		case DetailNone:
			p.Title = i18n.T(lang, "push.newMail", nil)
		default:
			p.Title = senderLabel(newest.From)
			p.Body = newest.Subject
		}
		p.Open = &Open{
			AccountID:   newest.AccountID,
			Folder:      newest.Folder,
			UID:         newest.UID,
			UIDValidity: newest.UIDValidity,
		}
	}
	return marshal(p)
}

// BuildReauth tells the person an account's password was refused, so its
// mail no longer notifies until they sign in again.
func BuildReauth(accountID, address, lang string, badge int) ([]byte, error) {
	return marshal(Payload{
		Kind:  KindReauth,
		Title: i18n.T(lang, "push.reauth.title", nil),
		Body:  i18n.T(lang, "push.reauth.body", map[string]any{"address": address}),
		Tag:   "reauth:" + accountID,
		Badge: badge,
	})
}

// knownDetail tells a stored choice from a missing one; a person who never
// chose has the default, full detail.
func knownDetail(detail string) bool {
	return detail == DetailFull || detail == DetailSender || detail == DetailNone
}

// senderLabel is the sender's name, or their address when the mail gave none.
func senderLabel(s live.Sender) string {
	if s.Name != "" {
		return s.Name
	}
	return s.Email
}

func marshal(p Payload) ([]byte, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("push: payload: %w", err)
	}
	return b, nil
}
