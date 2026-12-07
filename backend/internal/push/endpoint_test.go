package push

import (
	"errors"
	"testing"
)

func TestCheckEndpoint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw string
		ok  bool
	}{
		{"https://fcm.googleapis.com/fcm/send/abc", true},
		{"https://fcm.googleapis.com:443/fcm/send/abc", true},
		{"https://updates.push.services.mozilla.com/wpush/v2/abc", true},
		{"https://web.push.apple.com/abc", true},
		{"https://api.push.apple.com/abc", true},
		{"https://wns2-par02p.notify.windows.com/w/?token=abc", true},

		{"http://fcm.googleapis.com/fcm/send/abc", false},
		{"ftp://fcm.googleapis.com/x", false},
		{"fcm.googleapis.com/fcm/send/abc", false},
		{"https://alice:secret@fcm.googleapis.com/x", false},
		{"https://alice@fcm.googleapis.com/x", false},
		{"https://fcm.googleapis.com:8443/x", false},
		{"https://fcm.googleapis.com:80/x", false},
		{"https://127.0.0.1/x", false},
		{"https://[::1]/x", false},
		{"https://10.0.0.1:443/x", false},
		{"https://push.apple.com/x", false},
		{"https://.push.apple.com/x", false},
		{"https://evilpush.apple.com/x", false},
		{"https://notify.windows.com/x", false},
		{"https://fcm.googleapis.com.example.com/x", false},
		{"https://googleapis.com/x", false},
		{"https://example.com/x", false},
		{"https://localhost/x", false},
		{"https://FCM.googleapis.com/x", true},
		{"https:///x", false},
		{"", false},
		{"%zz", false},
	}
	for _, tt := range tests {
		err := CheckEndpoint(tt.raw)
		if tt.ok && err != nil {
			t.Errorf("%q refused: %v", tt.raw, err)
		}
		if !tt.ok && !errors.Is(err, ErrEndpointRefused) {
			t.Errorf("%q: err = %v, want refused", tt.raw, err)
		}
	}
}
