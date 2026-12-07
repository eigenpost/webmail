package pool

import (
	"testing"
	"time"
)

func TestConfigFrom(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		env     map[string]string
		want    func(Config) bool
		wantErr bool
	}{
		{
			name: "defaults",
			env:  nil,
			want: func(c Config) bool {
				return c.Enabled && c.PerAccount == 4 && c.MaxTotal == 200 &&
					c.IdleTimeout == 5*time.Minute && c.LivenessAfter == 60*time.Second &&
					c.UnreachableRecheck == 15*time.Second && c.ProbedRecently == 45*time.Second
			},
		},
		{name: "off", env: map[string]string{"EIGENPOST_IMAP_POOL": "off"}, want: func(c Config) bool { return !c.Enabled }},
		{name: "OFF upper case", env: map[string]string{"EIGENPOST_IMAP_POOL": "OFF"}, want: func(c Config) bool { return !c.Enabled }},
		{name: "on", env: map[string]string{"EIGENPOST_IMAP_POOL": "on"}, want: func(c Config) bool { return c.Enabled }},
		{name: "bad switch", env: map[string]string{"EIGENPOST_IMAP_POOL": "maybe"}, wantErr: true},
		{name: "per account", env: map[string]string{"EIGENPOST_IMAP_POOL_PER_ACCOUNT": "6"}, want: func(c Config) bool { return c.PerAccount == 6 }},
		{name: "per account below 2", env: map[string]string{"EIGENPOST_IMAP_POOL_PER_ACCOUNT": "1"}, wantErr: true},
		{name: "per account not a number", env: map[string]string{"EIGENPOST_IMAP_POOL_PER_ACCOUNT": "four"}, wantErr: true},
		{name: "max", env: map[string]string{"EIGENPOST_IMAP_POOL_MAX": "50"}, want: func(c Config) bool { return c.MaxTotal == 50 }},
		{name: "max below per account", env: map[string]string{"EIGENPOST_IMAP_POOL_MAX": "3"}, wantErr: true},
		{name: "max not a number", env: map[string]string{"EIGENPOST_IMAP_POOL_MAX": "lots"}, wantErr: true},
		{name: "idle", env: map[string]string{"EIGENPOST_IMAP_POOL_IDLE": "90s"}, want: func(c Config) bool { return c.IdleTimeout == 90*time.Second }},
		{name: "idle unparseable", env: map[string]string{"EIGENPOST_IMAP_POOL_IDLE": "5"}, wantErr: true},
		{name: "idle zero", env: map[string]string{"EIGENPOST_IMAP_POOL_IDLE": "0s"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := configFrom(func(k string) string { return tt.env[k] })
			if tt.wantErr {
				if err == nil {
					t.Fatalf("configFrom() = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("configFrom() error = %v", err)
			}
			if !tt.want(got) {
				t.Fatalf("configFrom() = %+v, not as expected", got)
			}
		})
	}
}
