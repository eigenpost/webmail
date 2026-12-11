package mailadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The addresses every domain has beside its people's: Postmaster and Abuse
// are written to by other mail servers' administrators and reach a person,
// and NoReply only sends Eigenpost's own mail about the domain's mailboxes.
const (
	Postmaster = "postmaster"
	Abuse      = "abuse"
	NoReply    = "noreply"
)

// SystemAddressState is how one of a domain's system addresses is set up.
type SystemAddressState string

const (
	// SystemAddressReady: postmaster or abuse reaches DeliverTo, or noreply
	// can send.
	SystemAddressReady SystemAddressState = "ready"
	// SystemAddressMissing: the address isn't there, or reaches nobody.
	SystemAddressMissing SystemAddressState = "missing"
	// SystemAddressInUse: an ordinary mailbox has the address, which is left
	// as it is. For postmaster and abuse that mailbox reads its mail.
	SystemAddressInUse SystemAddressState = "in_use"
)

// SystemAddress is one of a domain's system addresses.
type SystemAddress struct {
	Kind    string
	Address string
	State   SystemAddressState
	// DeliverTo is who gets its mail; empty for NoReply.
	DeliverTo []string
}

// NoReplyAccount reports whether name is the account of domain's own
// noreply, when it is a system mailbox.
func (m *Mox) NoReplyAccount(ctx context.Context, domain string) (string, bool, error) {
	address := NoReply + "@" + domain
	name, err := m.SystemMailboxOf(ctx, address)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrNotSupported):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	return name, true, nil
}

// SystemAddresses answers the domain's postmaster, abuse and noreply.
func (m *Mox) SystemAddresses(ctx context.Context, domain string) ([]SystemAddress, error) {
	localparts, aliases, err := m.DomainLocalparts(ctx, domain)
	if err != nil {
		return nil, err
	}
	out := make([]SystemAddress, 0, 3)
	for _, kind := range []string{Postmaster, Abuse} {
		a := SystemAddress{Kind: kind, Address: kind + "@" + domain, State: SystemAddressMissing, DeliverTo: []string{}}
		if alias, ok := aliases[kind]; ok {
			// One only its members may write to is closed to everyone it is for.
			if alias.PostPublic {
				a.State = SystemAddressReady
			}
			a.DeliverTo = append(a.DeliverTo, alias.Addresses...)
		} else if account, ok := localparts[kind]; ok && account != Postmaster+"@"+domain {
			a.State, a.DeliverTo = SystemAddressInUse, []string{account}
		}
		out = append(out, a)
	}
	a := SystemAddress{Kind: NoReply, Address: NoReply + "@" + domain, State: SystemAddressMissing, DeliverTo: []string{}}
	if _, ok := aliases[NoReply]; ok {
		a.State = SystemAddressInUse
	} else if _, ok := localparts[NoReply]; ok {
		_, system, err := m.NoReplyAccount(ctx, domain)
		if err != nil {
			return nil, err
		}
		a.State = SystemAddressInUse
		if system {
			a.State = SystemAddressReady
		}
	}
	return append(out, a), nil
}

// EnsureSystemAddresses makes the domain's system addresses that are missing:
// postmaster and abuse reach deliverTo, which must be addresses of the
// server, and noreply is a system mailbox. An address already set up, or
// used by a mailbox, stays as it is. The domain's reports keep going to the
// account they go to.
func (m *Mox) EnsureSystemAddresses(ctx context.Context, domain string, deliverTo []string) error {
	current, err := m.SystemAddresses(ctx, domain)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range current {
		if a.State != SystemAddressMissing {
			continue
		}
		if a.Kind == NoReply {
			if err := m.CreateSystemMailbox(ctx, a.Address); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", a.Address, err))
			}
			continue
		}
		to := deliverTo
		if len(a.DeliverTo) > 0 {
			to = a.DeliverTo
		}
		if err := m.SetDeliverTo(ctx, domain, a.Kind, to); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.Address, err))
		}
	}
	return errors.Join(errs...)
}

// SetDeliverTo makes the domain's postmaster or abuse, as kind says, reach
// exactly deliverTo. ErrAddressTaken when an ordinary mailbox has the
// address, *ErrRejected when one of deliverTo isn't the server's.
func (m *Mox) SetDeliverTo(ctx context.Context, domain, kind string, deliverTo []string) error {
	localparts, aliases, err := m.DomainLocalparts(ctx, domain)
	if err != nil {
		return err
	}
	if alias, ok := aliases[kind]; ok {
		return m.setAliasMembers(ctx, domain, kind, alias, deliverTo)
	}
	address := kind + "@" + domain
	account, held := localparts[kind]
	if held && account != Postmaster+"@"+domain {
		return ErrAddressTaken
	}
	if held {
		// mox refuses an alias beside an address, so the domain's own hidden
		// mailbox gives it up first.
		if err := m.AddressRemove(ctx, address); err != nil {
			return err
		}
	}
	err = m.AliasAdd(ctx, kind, domain, MoxAlias{Addresses: slices.Clone(deliverTo), PostPublic: true})
	if err != nil && held {
		if back := m.AddressAdd(context.WithoutCancel(ctx), address, account); back != nil {
			return errors.Join(err, fmt.Errorf("mailadmin: giving %s back to its mailbox: %w", address, back))
		}
	}
	return err
}

// setAliasMembers makes the alias reach exactly members, the new ones first,
// so it never has none, and lets anyone write to it.
func (m *Mox) setAliasMembers(ctx context.Context, domain, localpart string, alias MoxAlias, members []string) error {
	missing := func(of, in []string) []string {
		var out []string
		for _, a := range of {
			if !slices.ContainsFunc(in, func(b string) bool { return strings.EqualFold(a, b) }) {
				out = append(out, a)
			}
		}
		return out
	}
	if add := missing(members, alias.Addresses); len(add) > 0 {
		if err := m.AliasAddressesAdd(ctx, localpart, domain, add); err != nil {
			return err
		}
	}
	if remove := missing(alias.Addresses, members); len(remove) > 0 {
		if err := m.AliasAddressesRemove(ctx, localpart, domain, remove); err != nil {
			return err
		}
	}
	if !alias.PostPublic {
		return m.AliasUpdate(ctx, localpart, domain, true, alias.ListMembers, alias.AllowMsgFrom)
	}
	return nil
}

// LeaveSystemAddresses takes the account out of every domain's postmaster
// and abuse, as mox keeps an account one of them reaches. One that would
// reach nobody reaches instead from now on; without an instead it goes back to
// not being set up.
func (m *Mox) LeaveSystemAddresses(ctx context.Context, account, instead string) error {
	own, err := m.Account(ctx, account)
	if err != nil {
		return err
	}
	isOwn := func(a string) bool {
		return slices.ContainsFunc(own.Addresses, func(b string) bool { return strings.EqualFold(a, b) })
	}
	domains, err := m.Domains(ctx)
	if err != nil {
		return err
	}
	for _, d := range domains {
		_, aliases, err := m.DomainLocalparts(ctx, d.Name)
		if err != nil {
			return err
		}
		for _, kind := range []string{Postmaster, Abuse} {
			alias, ok := aliases[kind]
			if !ok || !slices.ContainsFunc(alias.Addresses, isOwn) {
				continue
			}
			left := slices.DeleteFunc(slices.Clone(alias.Addresses), isOwn)
			if len(left) == 0 {
				if instead == "" || isOwn(instead) {
					if err := m.unsetDeliverTo(ctx, d.Name, kind); err != nil {
						return err
					}
					continue
				}
				left = []string{instead}
			}
			if err := m.setAliasMembers(ctx, d.Name, kind, alias, left); err != nil {
				return err
			}
		}
	}
	return nil
}

// unsetDeliverTo takes the domain's postmaster or abuse away; a postmaster
// goes back to the domain's own hidden mailbox, when there is one.
func (m *Mox) unsetDeliverTo(ctx context.Context, domain, kind string) error {
	if err := m.AliasRemove(ctx, kind, domain); err != nil {
		return err
	}
	if kind != Postmaster {
		return nil
	}
	address := Postmaster + "@" + domain
	if _, err := m.Account(ctx, address); errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	return m.AddressAdd(ctx, address, address)
}
