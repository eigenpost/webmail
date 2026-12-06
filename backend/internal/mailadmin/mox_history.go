package mailadmin

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// HistoryKept is how long Eigenpost has mox keep a record of each account's
// messages once they left the queue. The delivery history shows only those
// records, and mox keeps none for a new account.
const HistoryKept = 30 * 24 * time.Hour

// KeepHistory has mox keep the account's finished messages for HistoryKept
// when it keeps none. A period someone already chose stays.
func (m *Mox) KeepHistory(ctx context.Context, name string) error {
	account, err := m.Account(ctx, name)
	if err != nil {
		return err
	}
	if account.KeepRetiredMessages > 0 {
		return nil
	}
	return m.SetKeepRetiredMessages(ctx, name, HistoryKept)
}

// KeepHistoryEverywhere does KeepHistory for every account, going on past
// one that fails, and returns the failures together.
func (m *Mox) KeepHistoryEverywhere(ctx context.Context) error {
	all, _, err := m.Accounts(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range all {
		if err := m.KeepHistory(ctx, name); err != nil {
			errs = append(errs, fmt.Errorf("account %s: %w", name, err))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}
