package push

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/eigenpost/webmail/backend/internal/i18n"
	"github.com/eigenpost/webmail/backend/internal/live"
)

// Payload kinds.
const (
	KindArrived = "arrived"
	KindReauth  = "reauth"
	KindNotice  = "notice"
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
	// Open is what a tap opens: the message, or its folder when several
	// arrived in one folder; null when they span folders or accounts.
	Open *Open `json:"open"`
}

// Open names one message, or a folder without a UID (IMAP UIDs start at 1,
// so zero never names a message).
type Open struct {
	AccountID   string `json:"accountId"`
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid,omitempty"`
	UIDValidity uint32 `json:"uidValidity,omitempty"`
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
		if oneFolder(data.Messages) {
			p.Open = &Open{AccountID: newest.AccountID, Folder: newest.Folder}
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

// oneFolder reports whether every listed message is in the same folder of the
// same account, so a tap can open that folder.
func oneFolder(messages []live.ArrivedMessage) bool {
	for _, m := range messages[1:] {
		if m.AccountID != messages[0].AccountID || m.Folder != messages[0].Folder {
			return false
		}
	}
	return true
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

// Notice is a scheduled message that wasn't sent, for the push that says
// so. Subject is read from the stored message when the push is built and
// kept nowhere else.
type Notice struct {
	AccountID   string
	Folder      string
	UID         uint32
	UIDValidity uint32
	Subject     string
}

// BuildNotice tells the person a scheduled message wasn't sent; a tap opens
// it in its folder. The subject shows only where they let a notification
// show what a message is about (full detail); detail and lang are as for
// BuildArrived.
func BuildNotice(n Notice, detail, lang string, badge int) ([]byte, error) {
	p := Payload{
		Kind:  KindNotice,
		Title: i18n.T(lang, "push.scheduled.notSent", nil),
		Tag:   fmt.Sprintf("scheduled:%s:%d", n.AccountID, n.UID),
		Badge: badge,
		Open: &Open{
			AccountID:   n.AccountID,
			Folder:      n.Folder,
			UID:         n.UID,
			UIDValidity: n.UIDValidity,
		},
	}
	if detail == DetailFull || !knownDetail(detail) {
		p.Body = n.Subject
	}
	return marshal(p)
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
