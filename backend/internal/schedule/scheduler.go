package schedule

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/push"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

const (
	// claimEvery is how often due messages are looked for. A message goes
	// out at most this long after its time.
	claimEvery = 15 * time.Second
	// maxInFlight is how many messages one scheduler sends at once, and so
	// the most it claims in one go.
	maxInFlight = 10
	// staleAfter is how long a claimed row may stay sending before any
	// scheduler takes it for one that stopped mid-send.
	staleAfter = 10 * time.Minute
	// sendTimeout bounds one message from its claim to the end of SMTP. It
	// stays well under staleAfter, so a live scheduler's send is never taken
	// for a stopped one.
	sendTimeout = 5 * time.Minute
	// afterSendTimeout bounds the work after a message went out: the Sent
	// copy, marking the original, and removing it from Scheduled.
	afterSendTimeout = 2 * time.Minute
	// storeTimeout bounds one database call made outside a request.
	storeTimeout = 10 * time.Second
	// giveUpAfter is how long past its time an unreachable server is
	// retried before the message is failed.
	giveUpAfter = 24 * time.Hour
)

// retryDelays are the waits after the first failed tries to reach the
// server; later tries wait the last one.
var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// ErrStopped is a send asked for after the scheduler stopped.
var ErrStopped = errors.New("schedule: scheduler stopped")

// Rows is the part of Store the scheduler uses.
type Rows interface {
	ClaimDue(ctx context.Context, now time.Time, limit int) ([]Scheduled, error)
	ClaimOne(ctx context.Context, accountID string, uid uint32, now time.Time) (Scheduled, error)
	MarkSent(ctx context.Context, id string) error
	MarkFailed(ctx context.Context, id string, failure Failure) error
	Retry(ctx context.Context, id string, nextAttemptAt time.Time, attempts int) error
	Delete(ctx context.Context, id string) error
	RecoverStale(ctx context.Context, claimedBefore time.Time) ([]Scheduled, error)
}

// Mailbox is what sending needs from a session on the account's mail
// server; imap.Engine has it.
type Mailbox interface {
	OriginMarker
	FetchRaw(ctx context.Context, folder string, uid, uidValidity uint32) ([]byte, error)
	ServerFilesSentMail(ctx context.Context) (bool, error)
	SaveSentCopy(ctx context.Context, raw []byte) error
	DeleteUID(ctx context.Context, folder string, uid, uidValidity uint32) error
	Close(ctx context.Context) error
}

// Accounts reaches an account's servers outside any request: the row says
// whose account it is.
type Accounts interface {
	// Mailbox opens a session on the account's mail server; the caller
	// closes it. A stored password the server refused is
	// *imap.ErrReauthRequired.
	Mailbox(ctx context.Context, userID, accountID string) (Mailbox, error)
	// Outgoing is the account's SMTP settings; config.ErrSMTPNotConfigured
	// when it has none.
	Outgoing(ctx context.Context, userID, accountID string) (smtp.SMTPConfig, error)
}

// Relay hands composed bytes to SMTP; *smtp.Client is the real one.
type Relay interface {
	SendRaw(ctx context.Context, cfg smtp.SMTPConfig, from string, rcpts []string, raw []byte) error
}

// Notifier tells a person a message wasn't sent; *push.Manager is the real
// one. Notice must return at once.
type Notifier interface {
	Notice(userID string, n push.Notice)
}

// Scheduler sends the due messages in the accounts' Scheduled folders.
type Scheduler struct {
	rows     Rows
	accounts Accounts
	relay    Relay
	notifier Notifier
	logger   *slog.Logger

	// Tunables, replaced by tests.
	now      func() time.Time
	interval time.Duration

	// slots holds one token per send in flight from the loop.
	slots chan struct{}

	mu         sync.Mutex
	started    bool
	stopped    bool
	stopLoop   context.CancelFunc
	sendCtx    context.Context
	stopSends  context.CancelFunc
	loopDone   chan struct{}
	sendsGroup sync.WaitGroup
}

// New returns a scheduler; nothing runs until Start. notifier may be nil,
// when pushes are off.
func New(rows Rows, accounts Accounts, relay Relay, notifier Notifier, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		rows:     rows,
		accounts: accounts,
		relay:    relay,
		notifier: notifier,
		logger:   logger,
		now:      time.Now,
		interval: claimEvery,
		slots:    make(chan struct{}, maxInFlight),
		loopDone: make(chan struct{}),
	}
}

// Start begins looking for due messages. Sends end when ctx does or at Stop.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || s.stopped {
		return
	}
	s.started = true
	loopCtx, stopLoop := context.WithCancel(ctx)
	s.stopLoop = stopLoop
	s.sendCtx, s.stopSends = context.WithCancel(ctx)
	go s.loop(loopCtx)
}

// Stop stops claiming, lets the sends in flight finish until ctx ends, then
// cancels the rest and waits for them. A send cut off mid-SMTP is failed as
// uncertain: it may have gone out.
func (s *Scheduler) Stop(ctx context.Context) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	started := s.started
	s.mu.Unlock()
	if !started {
		return
	}
	s.stopLoop()
	<-s.loopDone

	done := make(chan struct{})
	go func() {
		s.sendsGroup.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.stopSends()
		<-done
	}
	s.stopSends()
}

// SendNow sends accountID's scheduled message uid at once, whether it was
// waiting or had failed. It returns when the send has started: ErrNotFound
// when there's no schedule, ErrBusy when it's already being sent.
func (s *Scheduler) SendNow(ctx context.Context, accountID string, uid uint32) error {
	sendCtx, ok := s.begin()
	if !ok {
		return ErrStopped
	}
	row, err := s.rows.ClaimOne(ctx, accountID, uid, s.now())
	if err != nil {
		s.sendsGroup.Done()
		return err
	}
	go func() {
		defer s.sendsGroup.Done()
		s.send(sendCtx, row)
	}()
	return nil
}

// begin counts a send about to start; false once stopped or before Start.
func (s *Scheduler) begin() (context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return nil, false
	}
	s.sendsGroup.Add(1)
	return s.sendCtx, true
}

func (s *Scheduler) loop(ctx context.Context) {
	defer close(s.loopDone)
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tick fails the sends a stopped scheduler left behind, then claims as many
// due messages as there are free slots and starts sending them.
func (s *Scheduler) tick(ctx context.Context) {
	s.recoverStale(ctx)

	free := s.takeSlots()
	if free == 0 {
		return
	}
	claimCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	rows, err := s.rows.ClaimDue(claimCtx, s.now(), free)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("schedule: claiming due messages failed", "error", err)
		}
		rows = nil
	}
	for range free - len(rows) {
		<-s.slots
	}
	for _, row := range rows {
		sendCtx, ok := s.begin()
		if !ok {
			// Stopping between the claim and here: nothing was sent, so the
			// row can wait for the next start.
			s.putBack(row)
			<-s.slots
			continue
		}
		go func() {
			defer s.sendsGroup.Done()
			defer func() { <-s.slots }()
			s.send(sendCtx, row)
		}()
	}
}

// takeSlots takes every free send slot and returns how many it took.
func (s *Scheduler) takeSlots() int {
	for n := 0; ; n++ {
		select {
		case s.slots <- struct{}{}:
		default:
			return n
		}
	}
}

// recoverStale fails, as uncertain, every row a scheduler claimed and never
// finished, and tells their people.
func (s *Scheduler) recoverStale(ctx context.Context) {
	storeCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	stale, err := s.rows.RecoverStale(storeCtx, s.now().Add(-staleAfter))
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("schedule: recovering interrupted sends failed", "error", err)
		}
		return
	}
	for _, row := range stale {
		s.logger.Warn("schedule: a send was interrupted; it may have gone out", "scheduleId", row.ID, "accountId", row.AccountID)
		sendCtx, ok := s.begin()
		if !ok {
			return
		}
		// The notice reads the subject from the mail server; that mustn't
		// hold up the claim.
		go func() {
			defer s.sendsGroup.Done()
			ctx, cancel := context.WithTimeout(sendCtx, sendTimeout)
			defer cancel()
			s.notify(row, s.storedSubject(ctx, row))
		}()
	}
}

// send runs the whole sequence for one claimed row.
func (s *Scheduler) send(ctx context.Context, row Scheduled) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	log := s.logger.With("scheduleId", row.ID, "accountId", row.AccountID)

	cfg, err := s.accounts.Outgoing(ctx, row.UserID, row.AccountID)
	if err != nil {
		s.settle(ctx, log, row, nil, err, false)
		return
	}
	mailbox, err := s.accounts.Mailbox(ctx, row.UserID, row.AccountID)
	if err != nil {
		s.settle(ctx, log, row, nil, err, false)
		return
	}
	defer closeMailbox(ctx, log, mailbox)

	raw, err := mailbox.FetchRaw(ctx, row.Folder, row.UID, row.UIDValidity)
	if err != nil {
		if isGone(err) {
			// Deleted or moved by hand: the schedule ends with it.
			log.Info("schedule: the scheduled message is gone; schedule ended", "error", err)
			s.deleteRow(ctx, log, row)
			return
		}
		s.settle(ctx, log, row, nil, err, false)
		return
	}

	sentAt := s.now()
	from, rcpts, out, err := envelope(raw, sentAt)
	if err != nil {
		// Eigenpost composed it, so this is a message changed by hand on the
		// server; sending it as it is can't work.
		s.fail(ctx, log, row, raw, FailureRejected, err)
		return
	}
	if err := s.relay.SendRaw(ctx, cfg, from, rcpts, out); err != nil {
		s.settle(ctx, log, row, raw, err, true)
		return
	}
	log.Info("schedule: sent", "recipients", len(rcpts))
	s.afterSend(ctx, log, row, mailbox, raw, sentAt)
}

// envelope reads what SMTP needs from a stored message: its sender, its
// recipients and the bytes to send.
func envelope(raw []byte, now time.Time) (from string, rcpts []string, out []byte, err error) {
	if from, err = EnvelopeFrom(raw); err != nil {
		return "", nil, nil, err
	}
	if rcpts, err = Recipients(raw); err != nil {
		return "", nil, nil, err
	}
	if len(rcpts) == 0 {
		return "", nil, nil, errors.New("schedule: the message has no recipients")
	}
	if out, err = PrepareForSending(raw, now); err != nil {
		return "", nil, nil, err
	}
	return from, rcpts, out, nil
}

// afterSend records the send, then does what a normal send does after
// delivery. The message is out: none of this may fail it, and shutting
// down doesn't skip it.
func (s *Scheduler) afterSend(ctx context.Context, log *slog.Logger, row Scheduled, mailbox Mailbox, raw []byte, sentAt time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), afterSendTimeout)
	defer cancel()

	storeCtx, storeCancel := context.WithTimeout(ctx, storeTimeout)
	err := s.rows.MarkSent(storeCtx, row.ID)
	storeCancel()
	if err != nil {
		log.Error("schedule: sent, but recording it failed", "error", err)
	}

	s.saveSentCopy(ctx, log, mailbox, raw, sentAt)

	if row.Origin != nil {
		if err := MarkOrigin(ctx, mailbox, *row.Origin); err != nil {
			level := slog.LevelWarn
			if errors.Is(err, ErrKeywordNotKept) || errors.Is(err, ErrOriginGone) {
				level = slog.LevelInfo
			}
			log.Log(ctx, level, "schedule: sent, but the original wasn't marked", "kind", row.Origin.Kind, "error", err)
		}
	}

	if err := mailbox.DeleteUID(ctx, row.Folder, row.UID, row.UIDValidity); err != nil && !isGone(err) {
		// The row stays, sent: it is never claimed or listed again, and it
		// keeps send now and cancel from acting on a message that went out.
		log.Warn("schedule: sent, but removing it from Scheduled failed", "error", err)
		return
	}
	s.deleteRow(ctx, log, row)
}

// saveSentCopy stores what went out in Sent, with Bcc as a normal send
// keeps it, unless the server files sent mail itself.
func (s *Scheduler) saveSentCopy(ctx context.Context, log *slog.Logger, mailbox Mailbox, raw []byte, sentAt time.Time) {
	filesItself, err := mailbox.ServerFilesSentMail(ctx)
	if err != nil {
		log.Warn("schedule: sent, but the Sent copy wasn't saved", "error", err)
		return
	}
	if filesItself {
		return
	}
	copyRaw, err := PrepareSentCopy(raw, sentAt)
	if err != nil {
		log.Warn("schedule: sent, but the Sent copy wasn't saved", "error", err)
		return
	}
	if err := mailbox.SaveSentCopy(ctx, copyRaw); err != nil {
		log.Warn("schedule: sent, but the Sent copy wasn't saved", "error", err)
	}
}

// settle ends a send that failed with err. smtpStarted says whether the
// message was handed to SMTP, after which a cut-off send may have gone out.
func (s *Scheduler) settle(ctx context.Context, log *slog.Logger, row Scheduled, raw []byte, err error, smtpStarted bool) {
	var reauth *imap.ErrReauthRequired
	var rejected *smtp.SendRejected
	var invalid *smtp.ErrInvalidMessage
	var unavailable *imap.ErrUnavailable
	switch {
	case errors.As(err, &reauth):
		s.fail(ctx, log, row, raw, FailureAuth, err)
	case errors.As(err, &rejected), errors.As(err, &invalid), errors.Is(err, config.ErrSMTPNotConfigured):
		s.fail(ctx, log, row, raw, FailureRejected, err)
	case errors.As(err, &unavailable):
		s.retry(ctx, log, row, raw, err)
	case smtpStarted && isCtxErr(err):
		s.fail(ctx, log, row, raw, FailureUncertain, err)
	case errors.Is(ctx.Err(), context.Canceled):
		// Stopping before anything reached SMTP: nothing was sent.
		s.putBack(row)
	default:
		s.retry(ctx, log, row, raw, err)
	}
}

// retry puts row back to wait with backoff, or fails it as unreachable
// once its time is giveUpAfter past.
func (s *Scheduler) retry(ctx context.Context, log *slog.Logger, row Scheduled, raw []byte, cause error) {
	now := s.now()
	deadline := row.SendAt.Add(giveUpAfter)
	if !now.Before(deadline) {
		s.fail(ctx, log, row, raw, FailureUnreachable, cause)
		return
	}
	attempts := row.Attempts + 1
	next := now.Add(retryDelay(attempts))
	if next.After(deadline) {
		// One last try at the deadline, rather than giving up early.
		next = deadline
	}
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	err := s.rows.Retry(storeCtx, row.ID, next, attempts)
	if errors.Is(err, ErrNotFound) {
		// Cancelled meanwhile, or already failed as interrupted.
		return
	}
	if err != nil {
		log.Error("schedule: putting a failed send back failed", "error", err, "cause", cause)
		return
	}
	log.Info("schedule: the server couldn't be reached; trying again", "attempts", attempts, "next", next, "error", cause)
}

// retryDelay is the wait after the attempts-th failed try.
func retryDelay(attempts int) time.Duration {
	return retryDelays[min(attempts, len(retryDelays))-1]
}

// putBack returns a claimed row untouched, due at once: nothing was sent.
func (s *Scheduler) putBack(row Scheduled) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if err := s.rows.Retry(ctx, row.ID, s.now(), row.Attempts); err != nil {
		s.logger.Error("schedule: putting back an unsent message failed; it will show as interrupted", "scheduleId", row.ID, "error", err)
	}
}

// fail marks row failed and tells its person.
func (s *Scheduler) fail(ctx context.Context, log *slog.Logger, row Scheduled, raw []byte, failure Failure, cause error) {
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	err := s.rows.MarkFailed(storeCtx, row.ID, failure)
	if errors.Is(err, ErrNotFound) {
		// Cancelled meanwhile, or already failed as interrupted and told.
		return
	}
	if err != nil {
		log.Error("schedule: recording a failed send failed", "failure", failure, "error", err, "cause", cause)
		return
	}
	log.Warn("schedule: not sent", "failure", failure, "error", cause)
	subject := ""
	if raw != nil {
		subject = subjectOf(log, raw)
	}
	s.notify(row, subject)
}

func (s *Scheduler) notify(row Scheduled, subject string) {
	if s.notifier == nil {
		return
	}
	s.notifier.Notice(row.UserID, push.Notice{
		AccountID:   row.AccountID,
		Folder:      row.Folder,
		UID:         row.UID,
		UIDValidity: row.UIDValidity,
		Subject:     subject,
	})
}

// storedSubject reads row's subject from the mail server, "" when it can't.
func (s *Scheduler) storedSubject(ctx context.Context, row Scheduled) string {
	log := s.logger.With("scheduleId", row.ID, "accountId", row.AccountID)
	mailbox, err := s.accounts.Mailbox(ctx, row.UserID, row.AccountID)
	if err != nil {
		log.Info("schedule: reading the subject for a notice failed", "error", err)
		return ""
	}
	defer closeMailbox(ctx, log, mailbox)
	raw, err := mailbox.FetchRaw(ctx, row.Folder, row.UID, row.UIDValidity)
	if err != nil {
		log.Info("schedule: reading the subject for a notice failed", "error", err)
		return ""
	}
	return subjectOf(log, raw)
}

func subjectOf(log *slog.Logger, raw []byte) string {
	subject, err := Subject(raw)
	if err != nil {
		log.Info("schedule: the subject for a notice can't be read", "error", err)
	}
	return subject
}

func (s *Scheduler) deleteRow(ctx context.Context, log *slog.Logger, row Scheduled) {
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := s.rows.Delete(storeCtx, row.ID); err != nil {
		log.Error("schedule: deleting a finished schedule failed", "error", err)
	}
}

func closeMailbox(ctx context.Context, log *slog.Logger, mailbox Mailbox) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := mailbox.Close(ctx); err != nil {
		log.Warn("schedule: closing the mail session failed", "error", err)
	}
}

// isGone reports a stored message that no longer exists as it was
// scheduled: deleted, or its folder recreated under a new UIDVALIDITY.
func isGone(err error) bool {
	var notFound *imap.ErrNotFound
	var changed *imap.ErrUIDValidityChanged
	return errors.As(err, &notFound) || errors.As(err, &changed) || errors.Is(err, imap.ErrFolderGone)
}

func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
