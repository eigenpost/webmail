package mailadmin_test

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// moxConf is mox.conf as the install writes it: a public listener behind NAT
// and one on loopback for the webmail.
const moxConf = "# Written once by install.sh.\n" +
	"DataDir: ../data\n" +
	"Hostname: mail.example.com\n" +
	"Listeners:\n" +
	"\tpublic:\n" +
	"\t\tIPs:\n" +
	"\t\t\t- 10.0.0.5\n" +
	"\t\t\t- 2001:db8::5\n" +
	"\t\tNATIPs:\n" +
	"\t\t\t- 192.0.2.10\n" +
	"\t\tTLS:\n" +
	"\t\t\tACME: acme\n" +
	"\t\tSMTP:\n" +
	"\t\t\tEnabled: true\n" +
	"\t# the webmail's side\n" +
	"\tinternal:\n" +
	"\t\tIPs:\n" +
	"\t\t\t- 127.0.0.1\n" +
	"Postmaster:\n" +
	"\tAccount: postmaster\n"

func TestMoxListening(t *testing.T) {
	fake := moxtest.New(t)
	m := newMox(t, fake.URL, moxtest.Password)
	ctx := context.Background()

	fake.SetStaticConfig(moxConf)
	got, err := m.Listening(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// NAT addresses stand in for the listener's own; other listeners keep theirs.
	want := mailadmin.MoxListening{Addresses: []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("127.0.0.1")}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Listening = %+v, want %+v", got, want)
	}

	fake.SetStaticConfig("Listeners:\n\tpublic:\n\t\tIPs:\n\t\t\t- 0.0.0.0\n\t\t\t- 2001:db8::7\n")
	got, err = m.Listening(ctx)
	if err != nil || !got.Anywhere || !reflect.DeepEqual(got.Addresses, []netip.Addr{netip.MustParseAddr("2001:db8::7")}) {
		t.Errorf("Listening = %+v, %v, want 2001:db8::7 and anywhere", got, err)
	}

	var unavailable *mailadmin.ErrUnavailable
	fake.SetStaticConfig("DataDir: ../data\n")
	if _, err := m.Listening(ctx); !errors.As(err, &unavailable) {
		t.Errorf("without listeners: %v", err)
	}
	fake.SetStaticConfig("Listeners:\n\tpublic:\n\t\tIPs:\n\t\t\t- mail.example.com\n")
	if _, err := m.Listening(ctx); !errors.As(err, &unavailable) {
		t.Errorf("with a name for an address: %v", err)
	}
}
