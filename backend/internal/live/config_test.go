package live

import (
	"testing"
	"time"
)

func TestConfigFrom(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		env          map[string]string
		wantPoll     time.Duration
		wantRecovery time.Duration
		wantErr      bool
	}{
		{name: "defaults", wantPoll: 60 * time.Second, wantRecovery: 10 * time.Minute},
		{name: "poll", env: map[string]string{"EIGENPOST_LIVE_POLL_INTERVAL": "15s"}, wantPoll: 15 * time.Second, wantRecovery: 10 * time.Minute},
		{name: "recovery", env: map[string]string{"EIGENPOST_LIVE_RECOVERY_WINDOW": "30m"}, wantPoll: 60 * time.Second, wantRecovery: 30 * time.Minute},
		{name: "poll unparseable", env: map[string]string{"EIGENPOST_LIVE_POLL_INTERVAL": "often"}, wantErr: true},
		{name: "recovery negative", env: map[string]string{"EIGENPOST_LIVE_RECOVERY_WINDOW": "-1m"}, wantErr: true},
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
			if got.PollInterval != tt.wantPoll || got.RecoveryWindow != tt.wantRecovery {
				t.Fatalf("configFrom() = %+v, want poll %s, recovery %s", got, tt.wantPoll, tt.wantRecovery)
			}
		})
	}
}
