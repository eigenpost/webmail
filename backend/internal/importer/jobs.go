package importer

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// ErrRunning is a job started while another runs.
var ErrRunning = errors.New("importer: an import is running")

// ErrNoJob is an id no job has.
var ErrNoJob = errors.New("importer: no such job")

// keptJobs is how many ended jobs the runner remembers.
const keptJobs = 20

// The job states.
const (
	JobRunning  = "running"
	JobStopped  = "stopped"
	JobFinished = "finished"
)

// Job is one import as the admin app sees it.
type Job struct {
	ID         string
	Domain     string
	State      string
	StartedAt  time.Time
	FinishedAt *time.Time
	Mailboxes  []MailboxProgress
	// ResetPasswords are the mailboxes given a new password.
	ResetPasswords []string
}

// Runner runs one import at a time in the background, for the admin app.
// Jobs live in memory only: after a restart an import is started again and
// carries on from what the store recorded.
type Runner struct {
	importer *Importer
	// background ends every job when the server stops.
	background context.Context
	now        func() time.Time

	mu   sync.Mutex
	jobs []*job // oldest first
}

type job struct {
	Job
	cancel context.CancelFunc
	done   chan struct{}
}

// NewRunner runs jobs with im until background ends.
func NewRunner(background context.Context, im *Importer) *Runner {
	return &Runner{importer: im, background: background, now: time.Now}
}

// CheckDomain reports whether the bundled server serves domain: a
// *FieldError when it doesn't.
func (im *Importer) CheckDomain(ctx context.Context, domain string) error {
	_, err := im.Bundled.Domain(ctx, domain)
	if errors.Is(err, mailadmin.ErrNotFound) {
		return &FieldError{"domain", "not on the bundled mail server"}
	}
	if err != nil {
		return bundledErr(ctx, err)
	}
	return nil
}

// Start checks req (Normalize, CheckDomain) and copies its mailboxes in the
// background. It returns ErrRunning while another job runs.
func (r *Runner) Start(ctx context.Context, req Request) (Job, error) {
	req, err := Normalize(req)
	if err != nil {
		return Job{}, err
	}
	if err := r.importer.CheckDomain(ctx, req.Domain); err != nil {
		return Job{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.jobs, func(j *job) bool { return j.State == JobRunning }) {
		return Job{}, ErrRunning
	}
	jobCtx, cancel := context.WithCancel(r.background)
	j := &job{Job: Job{ID: rand.Text(), Domain: req.Domain, State: JobRunning, StartedAt: r.now().UTC()}, cancel: cancel, done: make(chan struct{})}
	for _, address := range req.Addresses() {
		j.Mailboxes = append(j.Mailboxes, MailboxProgress{Address: address, State: StateWaiting})
	}
	r.jobs = append(r.jobs, j)
	if len(r.jobs) > keptJobs {
		r.jobs = slices.Delete(r.jobs, 0, len(r.jobs)-keptJobs)
	}
	go r.run(jobCtx, j, req)
	return j.snapshot(), nil
}

// run copies each mailbox in turn. The request, and the passwords in it, go
// with this goroutine when it ends.
func (r *Runner) run(ctx context.Context, j *job, req Request) {
	defer close(j.done)
	defer j.cancel()
	// The form is read from the source once for the whole job; a source
	// that can't be named, or reached, fails every mailbox alike.
	req, unsettled := r.importer.ResolveForm(ctx, req)
	if unsettled != nil && ctx.Err() == nil {
		r.importer.logger().Warn("import: the source's sign-in form couldn't be settled", "code", Code(unsettled), "error", unsettled)
		r.mu.Lock()
		for i := range j.Mailboxes {
			j.Mailboxes[i].State, j.Mailboxes[i].Error = StateFailed, Code(unsettled)
		}
		r.mu.Unlock()
	}
	for i, address := range req.Addresses() {
		if unsettled != nil || ctx.Err() != nil {
			break
		}
		hooks := Hooks{Progress: func(p MailboxProgress) {
			r.mu.Lock()
			defer r.mu.Unlock()
			j.Mailboxes[i] = p
		}}
		p, err := r.importer.Mailbox(ctx, req, address, hooks)
		if err != nil && ctx.Err() == nil {
			r.importer.logger().Warn("import: a mailbox failed", "mailbox", address, "code", Code(err), "error", err)
		}
		req = req.Settled(p)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	finished := r.now().UTC()
	j.FinishedAt = &finished
	j.State = JobFinished
	if ctx.Err() != nil {
		j.State = JobStopped
		for i := range j.Mailboxes {
			if j.Mailboxes[i].State == StateWaiting || j.Mailboxes[i].State == StateCopying {
				j.Mailboxes[i].State = StateStopped
			}
		}
	}
}

// snapshot is a copy of the job safe to hand out; the caller holds the
// runner's lock or the job isn't running yet.
func (j *job) snapshot() Job {
	out := j.Job
	out.Mailboxes = slices.Clone(j.Mailboxes)
	out.ResetPasswords = nil
	for _, m := range out.Mailboxes {
		if m.Password == PasswordReset {
			out.ResetPasswords = append(out.ResetPasswords, m.Address)
		}
	}
	if j.FinishedAt != nil {
		at := *j.FinishedAt
		out.FinishedAt = &at
	}
	return out
}

// Probe looks at a source without signing in (Importer.Probe).
func (r *Runner) Probe(ctx context.Context, src Source) (Probe, error) {
	return r.importer.Probe(ctx, src)
}

// Job returns the job with id.
func (r *Runner) Job(id string) (Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.ID == id {
			return j.snapshot(), true
		}
	}
	return Job{}, false
}

// Jobs returns every job remembered, newest first.
func (r *Runner) Jobs() []Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Job, 0, len(r.jobs))
	for i := len(r.jobs) - 1; i >= 0; i-- {
		out = append(out, r.jobs[i].snapshot())
	}
	return out
}

// Stop stops the job with id and waits until it has stopped, or ctx ends.
// A job already ended is left as it is.
func (r *Runner) Stop(ctx context.Context, id string) (Job, error) {
	r.mu.Lock()
	var found *job
	for _, j := range r.jobs {
		if j.ID == id {
			found = j
		}
	}
	r.mu.Unlock()
	if found == nil {
		return Job{}, ErrNoJob
	}
	found.cancel()
	select {
	case <-found.done:
	case <-ctx.Done():
		return Job{}, ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return found.snapshot(), nil
}
