package imap

import (
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestSentinelErrorsWrapping(t *testing.T) {
	t.Parallel()
	underlying := io.EOF

	tests := []struct {
		name string
		err  error
	}{
		{
			name: "ErrReauthRequired wraps underlying error",
			err:  &ErrReauthRequired{Err: underlying},
		},
		{
			name: "ErrUnavailable wraps underlying error",
			err:  &ErrUnavailable{Err: underlying},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wrapped := fmt.Errorf("call site context: %w", tt.err)

			if !errors.Is(wrapped, underlying) {
				t.Errorf("errors.Is(wrapped, underlying) = false, want true")
			}

			var reauth *ErrReauthRequired
			var unavailable *ErrUnavailable
			switch tt.err.(type) {
			case *ErrReauthRequired:
				if !errors.As(wrapped, &reauth) {
					t.Fatalf("errors.As failed to find *ErrReauthRequired")
				}
				if reauth.Err != underlying {
					t.Errorf("reauth.Err = %v, want %v", reauth.Err, underlying)
				}
			case *ErrUnavailable:
				if !errors.As(wrapped, &unavailable) {
					t.Fatalf("errors.As failed to find *ErrUnavailable")
				}
				if unavailable.Err != underlying {
					t.Errorf("unavailable.Err = %v, want %v", unavailable.Err, underlying)
				}
			}
		})
	}
}

func TestErrReauthRequiredCustomUnderlying(t *testing.T) {
	t.Parallel()
	custom := errors.New("NO [AUTHENTICATIONFAILED] invalid credentials")
	err := &ErrReauthRequired{Err: custom}
	wrapped := fmt.Errorf("session.Connect: %w", err)

	if !errors.Is(wrapped, custom) {
		t.Errorf("errors.Is did not find custom underlying error through ErrReauthRequired")
	}

	var target *ErrReauthRequired
	if !errors.As(wrapped, &target) {
		t.Fatalf("errors.As failed to find *ErrReauthRequired")
	}
	if target.Err != custom {
		t.Errorf("target.Err = %v, want %v", target.Err, custom)
	}
}

func TestErrUnavailableCustomUnderlying(t *testing.T) {
	t.Parallel()
	custom := errors.New("dial tcp: connection refused")
	err := &ErrUnavailable{Err: custom}
	wrapped := fmt.Errorf("session.Connect: %w", err)

	if !errors.Is(wrapped, custom) {
		t.Errorf("errors.Is did not find custom underlying error through ErrUnavailable")
	}

	var target *ErrUnavailable
	if !errors.As(wrapped, &target) {
		t.Fatalf("errors.As failed to find *ErrUnavailable")
	}
	if target.Err != custom {
		t.Errorf("target.Err = %v, want %v", target.Err, custom)
	}
}

func TestErrUnsupportedCapability(t *testing.T) {
	t.Parallel()
	err := &ErrUnsupported{Capability: "CONDSTORE"}
	wrapped := fmt.Errorf("session.Sync: %w", err)

	var target *ErrUnsupported
	if !errors.As(wrapped, &target) {
		t.Fatalf("errors.As failed to find *ErrUnsupported")
	}
	if target.Capability != "CONDSTORE" {
		t.Errorf("target.Capability = %q, want %q", target.Capability, "CONDSTORE")
	}

	if got, want := err.Error(), "imap: unsupported capability: CONDSTORE"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestErrorsAreDistinguishable(t *testing.T) {
	t.Parallel()
	reauthErr := fmt.Errorf("op: %w", &ErrReauthRequired{Err: errors.New("no")})
	unavailableErr := fmt.Errorf("op: %w", &ErrUnavailable{Err: errors.New("dial failed")})
	unsupportedErr := fmt.Errorf("op: %w", &ErrUnsupported{Capability: "CONDSTORE"})

	var reauth *ErrReauthRequired
	var unavailable *ErrUnavailable
	var unsupported *ErrUnsupported

	if errors.As(reauthErr, &unavailable) {
		t.Errorf("ErrReauthRequired should not match *ErrUnavailable via errors.As")
	}
	if errors.As(unavailableErr, &reauth) {
		t.Errorf("ErrUnavailable should not match *ErrReauthRequired via errors.As")
	}
	if errors.As(unsupportedErr, &reauth) {
		t.Errorf("ErrUnsupported should not match *ErrReauthRequired via errors.As")
	}

	if !errors.As(reauthErr, &reauth) {
		t.Errorf("errors.As failed to find *ErrReauthRequired in reauthErr")
	}
	if !errors.As(unavailableErr, &unavailable) {
		t.Errorf("errors.As failed to find *ErrUnavailable in unavailableErr")
	}
	if !errors.As(unsupportedErr, &unsupported) {
		t.Errorf("errors.As failed to find *ErrUnsupported in unsupportedErr")
	}
}
