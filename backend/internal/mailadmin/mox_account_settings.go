package mailadmin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Settings of one account that mox otherwise leaves to the account itself:
// its junk filter, the mail it refused, how long it keeps a record of sent
// mail, and the addresses its mail is no longer sent to. Eigenpost's fork of mox
// lets the administrator make the same calls for any account.

// moxJunkFilter is mox's junk filter configuration, its word statistics'
// settings beside the threshold.
type moxJunkFilter struct {
	Threshold   float64
	Onegrams    bool
	Twograms    bool
	Threegrams  bool
	MaxPower    float64
	TopWords    int32
	IgnoreWords float64
	RareWords   int32
}

// defaultJunkFilter is the filter mox gives every new account, used when one
// is turned on that had none.
var defaultJunkFilter = moxJunkFilter{Threshold: 0.95, Onegrams: true, MaxPower: 0.01, TopWords: 10, IgnoreWords: 0.1, RareWords: 2}

// accountSettingsNow are the settings read back before one of them is
// changed, since mox saves some of them only together.
type accountSettingsNow struct {
	RejectsMailbox           string
	KeepRejects              bool
	JunkFilter               *moxJunkFilter
	KeepRetiredWebhookPeriod time.Duration
}

func (m *Mox) accountSettingsNow(ctx context.Context, name string) (accountSettingsNow, error) {
	var answer [2]json.RawMessage
	if err := m.call(ctx, "Account", []any{name}, &answer); err != nil {
		return accountSettingsNow{}, err
	}
	var a accountSettingsNow
	if err := decodeNullable(answer[0], &a); err != nil {
		return accountSettingsNow{}, err
	}
	return a, nil
}

// SetJunkThreshold sets the spam score above which the account's junk filter
// refuses mail, keeping the filter's other settings; 0 turns the filter off.
// A filter turned on gets the settings mox gives a new account.
func (m *Mox) SetJunkThreshold(ctx context.Context, name string, threshold float64) error {
	if threshold < 0 || threshold >= 1 {
		return &ErrRejected{Reason: "the junk threshold is between 0 and 1"}
	}
	if threshold == 0 {
		return m.call(ctx, "AccountJunkFilterSave", []any{name, nil}, nil)
	}
	now, err := m.accountSettingsNow(ctx, name)
	if err != nil {
		return err
	}
	filter := defaultJunkFilter
	if now.JunkFilter != nil {
		filter = *now.JunkFilter
	}
	filter.Threshold = threshold
	return m.call(ctx, "AccountJunkFilterSave", []any{name, filter}, nil)
}

// SetKeepRejects sets whether the account keeps the mail mox refused, in the
// mailbox it already files it in, rather than have it removed after a while.
func (m *Mox) SetKeepRejects(ctx context.Context, name string, keep bool) error {
	now, err := m.accountSettingsNow(ctx, name)
	if err != nil {
		return err
	}
	return m.call(ctx, "AccountRejectsSave", []any{name, now.RejectsMailbox, keep}, nil)
}

// RefusedMailbox is the mailbox Eigenpost has mox keep copies of refused mail
// in, the name mox itself gives it.
const RefusedMailbox = "Rejects"

// SetKeepRefused sets whether mox keeps a copy of the mail it refuses for
// the account, in RefusedMailbox, as it does unless told otherwise; other
// servers keep none. Turned on, it keeps the account's keep-rejects choice;
// turned off, that choice goes with it.
func (m *Mox) SetKeepRefused(ctx context.Context, name string, keep bool) error {
	if !keep {
		return m.call(ctx, "AccountRejectsSave", []any{name, "", false}, nil)
	}
	now, err := m.accountSettingsNow(ctx, name)
	if err != nil {
		return err
	}
	return m.call(ctx, "AccountRejectsSave", []any{name, RefusedMailbox, now.KeepRejects}, nil)
}

// SetKeepRetiredMessages sets how long mox keeps a record of the account's
// messages once they left the queue, 0 for not at all. How long it keeps
// those of its webhooks stays as it was.
func (m *Mox) SetKeepRetiredMessages(ctx context.Context, name string, period time.Duration) error {
	if period < 0 {
		return &ErrRejected{Reason: "a period can't be negative"}
	}
	now, err := m.accountSettingsNow(ctx, name)
	if err != nil {
		return err
	}
	// mox reads a time.Duration as nanoseconds.
	return m.call(ctx, "AccountKeepRetiredPeriodsSave", []any{name, int64(period), int64(now.KeepRetiredWebhookPeriod)}, nil)
}

// MoxSuppression is an address the account's mail is no longer sent to.
type MoxSuppression struct {
	// Address is the address as it was when suppressed.
	Address string
	// Reason is why, on one line: the bounce or complaint, or a note.
	Reason string
	At     time.Time
	// Manual is whether someone added it rather than a bounce or complaint.
	Manual bool
}

// Suppressions lists the addresses the account's mail isn't sent to, in
// mox's order.
func (m *Mox) Suppressions(ctx context.Context, name string) ([]MoxSuppression, error) {
	var answer []struct {
		Created         time.Time
		OriginalAddress string
		Manual          bool
		Reason          string
	}
	if err := m.call(ctx, "AccountSuppressionList", []any{name}, &answer); err != nil {
		return nil, err
	}
	out := make([]MoxSuppression, 0, len(answer))
	for _, s := range answer {
		reason, _, _ := strings.Cut(strings.TrimSpace(s.Reason), "\n")
		out = append(out, MoxSuppression{Address: s.OriginalAddress, Reason: strings.TrimSpace(reason), At: s.Created, Manual: s.Manual})
	}
	return out, nil
}

// SuppressionRemove lets the account's mail go to address again. An address
// that wasn't suppressed is no error; an account the server doesn't have is
// ErrNotFound.
func (m *Mox) SuppressionRemove(ctx context.Context, name, address string) error {
	err := m.call(ctx, "AccountSuppressionRemove", []any{name, address}, nil)
	// mox says the account is missing with "no such account", and the
	// address with its database's "absent".
	if errors.Is(err, ErrNotFound) && strings.HasSuffix(err.Error(), "remove suppression: absent") {
		return nil
	}
	return err
}
