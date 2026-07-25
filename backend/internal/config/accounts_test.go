package config

import (
	"strings"
	"testing"

	"github.com/jimmy-yazji/imapio/backend/internal/imap"
	"github.com/jimmy-yazji/imapio/backend/internal/smtp"
)

func setAccountEnv(t *testing.T, id string, fields map[string]string) {
	t.Helper()
	prefix := "IMAPIO_ACCOUNT_" + strings.ToUpper(id) + "_"
	for field, val := range fields {
		t.Setenv(prefix+field, val)
	}
}

func setSMTPAccountEnv(t *testing.T, id string, fields map[string]string) {
	t.Helper()
	prefix := "IMAPIO_ACCOUNT_" + strings.ToUpper(id) + "_SMTP_"
	for field, val := range fields {
		t.Setenv(prefix+field, val)
	}
}

func TestResolveAccount(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		fields  map[string]string
		want    imap.SessionConfig
		wantErr string // substring expected in error, "" means no error
	}{
		{
			name: "valid tls account",
			id:   "test",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "3143",
				"TLS_MODE": "tls",
				"USERNAME": "test@example.com",
				"SECRET":   "testpass",
			},
			want: imap.SessionConfig{
				AccountID: "test",
				Host:      "localhost",
				Port:      3143,
				TLSMode:   imap.TLSModeTLS,
				Username:  "test@example.com",
				Secret:    "testpass",
			},
		},
		{
			name: "case-insensitive tls mode and account id",
			id:   "Prod",
			fields: map[string]string{
				"HOST":     "imap.example.com",
				"PORT":     "993",
				"TLS_MODE": "STARTTLS",
				"USERNAME": "prod@example.com",
				"SECRET":   "s3cret",
			},
			want: imap.SessionConfig{
				AccountID: "Prod",
				Host:      "imap.example.com",
				Port:      993,
				TLSMode:   imap.TLSModeStartTLS,
				Username:  "prod@example.com",
				Secret:    "s3cret",
			},
		},
		{
			name: "none tls mode for local dev",
			id:   "dev",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "1143",
				"TLS_MODE": "none",
				"USERNAME": "dev@example.com",
				"SECRET":   "devpass",
			},
			want: imap.SessionConfig{
				AccountID: "dev",
				Host:      "localhost",
				Port:      1143,
				TLSMode:   imap.TLSModeNone,
				Username:  "dev@example.com",
				Secret:    "devpass",
			},
		},
		{
			name:    "empty account id",
			id:      "",
			wantErr: "accountID must not be empty",
		},
		{
			name:    "missing all env vars",
			id:      "ghost",
			wantErr: "missing required env var(s)",
		},
		{
			name: "missing secret only",
			id:   "partial",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "3143",
				"TLS_MODE": "tls",
				"USERNAME": "partial@example.com",
			},
			wantErr: "IMAPIO_ACCOUNT_PARTIAL_SECRET",
		},
		{
			name: "invalid port",
			id:   "badport",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "not-a-number",
				"TLS_MODE": "tls",
				"USERNAME": "badport@example.com",
				"SECRET":   "pw",
			},
			wantErr: "invalid",
		},
		{
			name: "invalid tls mode",
			id:   "badtls",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "3143",
				"TLS_MODE": "wat",
				"USERNAME": "badtls@example.com",
				"SECRET":   "pw",
			},
			wantErr: "unrecognized TLS mode",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.id != "" {
				setAccountEnv(t, tt.id, tt.fields)
			}

			got, err := ResolveAccount(tt.id)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("ResolveAccount(%q) = %+v, nil; want error containing %q", tt.id, got, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ResolveAccount(%q) error = %q; want substring %q", tt.id, err.Error(), tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("ResolveAccount(%q) unexpected error: %v", tt.id, err)
			}
			if got != tt.want {
				t.Fatalf("ResolveAccount(%q) = %+v; want %+v", tt.id, got, tt.want)
			}
		})
	}
}

func TestResolveSMTPAccount(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		fields  map[string]string
		want    smtp.SMTPConfig
		wantErr string // substring expected in error, "" means no error
	}{
		{
			name: "valid tls account",
			id:   "test",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "465",
				"TLS_MODE": "tls",
				"USERNAME": "test@example.com",
				"SECRET":   "testpass",
			},
			want: smtp.SMTPConfig{
				AccountID: "test",
				Host:      "localhost",
				Port:      465,
				TLSMode:   imap.TLSModeTLS,
				Username:  "test@example.com",
				Secret:    "testpass",
			},
		},
		{
			name: "case-insensitive tls mode and account id",
			id:   "Prod",
			fields: map[string]string{
				"HOST":     "smtp.example.com",
				"PORT":     "587",
				"TLS_MODE": "STARTTLS",
				"USERNAME": "prod@example.com",
				"SECRET":   "s3cret",
			},
			want: smtp.SMTPConfig{
				AccountID: "Prod",
				Host:      "smtp.example.com",
				Port:      587,
				TLSMode:   imap.TLSModeStartTLS,
				Username:  "prod@example.com",
				Secret:    "s3cret",
			},
		},
		{
			name: "none tls mode for local dev",
			id:   "dev",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "1587",
				"TLS_MODE": "none",
				"USERNAME": "dev@example.com",
				"SECRET":   "devpass",
			},
			want: smtp.SMTPConfig{
				AccountID: "dev",
				Host:      "localhost",
				Port:      1587,
				TLSMode:   imap.TLSModeNone,
				Username:  "dev@example.com",
				Secret:    "devpass",
			},
		},
		{
			name:    "empty account id",
			id:      "",
			wantErr: "accountID must not be empty",
		},
		{
			name:    "missing all env vars",
			id:      "ghost",
			wantErr: "missing required env var(s)",
		},
		{
			name: "missing secret only",
			id:   "partial",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "587",
				"TLS_MODE": "tls",
				"USERNAME": "partial@example.com",
			},
			wantErr: "IMAPIO_ACCOUNT_PARTIAL_SMTP_SECRET",
		},
		{
			name: "invalid port",
			id:   "badport",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "not-a-number",
				"TLS_MODE": "tls",
				"USERNAME": "badport@example.com",
				"SECRET":   "pw",
			},
			wantErr: "invalid",
		},
		{
			name: "invalid tls mode",
			id:   "badtls",
			fields: map[string]string{
				"HOST":     "localhost",
				"PORT":     "587",
				"TLS_MODE": "wat",
				"USERNAME": "badtls@example.com",
				"SECRET":   "pw",
			},
			wantErr: "unrecognized TLS mode",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.id != "" {
				setSMTPAccountEnv(t, tt.id, tt.fields)
			}

			got, err := ResolveSMTPAccount(tt.id)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("ResolveSMTPAccount(%q) = %+v, nil; want error containing %q", tt.id, got, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ResolveSMTPAccount(%q) error = %q; want substring %q", tt.id, err.Error(), tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("ResolveSMTPAccount(%q) unexpected error: %v", tt.id, err)
			}
			if got != tt.want {
				t.Fatalf("ResolveSMTPAccount(%q) = %+v; want %+v", tt.id, got, tt.want)
			}
		})
	}
}
