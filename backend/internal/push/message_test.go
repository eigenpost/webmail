package push

import (
	"encoding/json"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/live"
)

func arrived(count int, msgs ...live.ArrivedMessage) live.ArrivedData {
	return live.ArrivedData{Messages: msgs, Count: count}
}

var (
	lunch = live.ArrivedMessage{
		AccountID: "a1", Folder: "INBOX", UID: 42, UIDValidity: 7,
		From:    live.Sender{Name: "Alice Example", Email: "alice@example.com"},
		Subject: "Lunch on Friday?",
	}
	older = live.ArrivedMessage{
		AccountID: "a1", Folder: "INBOX", UID: 41, UIDValidity: 7,
		From:    live.Sender{Email: "bob@example.org"},
		Subject: "Earlier",
	}
	openLunch = `{"accountId":"a1","folder":"INBOX","uid":42,"uidValidity":7}`
)

func TestBuildArrived(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		data   live.ArrivedData
		detail string
		want   string
	}{
		{"full, one", arrived(1, lunch), DetailFull,
			`{"kind":"arrived","title":"Alice Example","body":"Lunch on Friday?","tag":"arrived:a1:INBOX","badge":3,"open":` + openLunch + `}`},
		{"sender, one", arrived(1, lunch), DetailSender,
			`{"kind":"arrived","title":"Alice Example","tag":"arrived:a1:INBOX","badge":3,"open":` + openLunch + `}`},
		{"none, one", arrived(1, lunch), DetailNone,
			`{"kind":"arrived","title":"New mail","tag":"arrived:a1:INBOX","badge":3,"open":` + openLunch + `}`},
		{"full, several", arrived(4, lunch, older), DetailFull,
			`{"kind":"arrived","title":"4 new messages","body":"Alice Example","tag":"arrived:a1:INBOX","badge":3,"open":{"accountId":"a1","folder":"INBOX"}}`},
		{"sender, several", arrived(4, lunch, older), DetailSender,
			`{"kind":"arrived","title":"4 new messages","tag":"arrived:a1:INBOX","badge":3,"open":{"accountId":"a1","folder":"INBOX"}}`},
		{"none, several", arrived(4, lunch, older), DetailNone,
			`{"kind":"arrived","title":"4 new messages","tag":"arrived:a1:INBOX","badge":3,"open":{"accountId":"a1","folder":"INBOX"}}`},
		{"no choice yet reads as full", arrived(1, lunch), "",
			`{"kind":"arrived","title":"Alice Example","body":"Lunch on Friday?","tag":"arrived:a1:INBOX","badge":3,"open":` + openLunch + `}`},
		{"sender without a name, one", arrived(1, older), DetailSender,
			`{"kind":"arrived","title":"bob@example.org","tag":"arrived:a1:INBOX","badge":3,"open":{"accountId":"a1","folder":"INBOX","uid":41,"uidValidity":7}}`},
		{"sender without a name, several", arrived(2, older, lunch), DetailFull,
			`{"kind":"arrived","title":"2 new messages","body":"bob@example.org","tag":"arrived:a1:INBOX","badge":3,"open":{"accountId":"a1","folder":"INBOX"}}`},
		{"one message without a subject", arrived(1, live.ArrivedMessage{AccountID: "a1", Folder: "INBOX", UID: 1, UIDValidity: 7, From: lunch.From}), DetailFull,
			`{"kind":"arrived","title":"Alice Example","tag":"arrived:a1:INBOX","badge":3,"open":{"accountId":"a1","folder":"INBOX","uid":1,"uidValidity":7}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BuildArrived(tt.data, tt.detail, "en", 3)
			if err != nil {
				t.Fatal(err)
			}
			assertJSON(t, got, tt.want)
		})
	}
}

func TestBuildArrived_Plural(t *testing.T) {
	t.Parallel()
	// The count, not how many messages are listed, decides: an arrival names
	// at most a few of its messages.
	for count, want := range map[int]string{2: "2 new messages", 12: "12 new messages"} {
		got, err := BuildArrived(arrived(count, lunch), DetailNone, "en", 0)
		if err != nil {
			t.Fatal(err)
		}
		var p Payload
		if err := json.Unmarshal(got, &p); err != nil {
			t.Fatal(err)
		}
		// Several in one folder open that folder, not a message.
		if p.Title != want || p.Open == nil || p.Open.UID != 0 {
			t.Errorf("count %d: title %q, open %v; want %q and the folder", count, p.Title, p.Open, want)
		}
	}
}

func TestBuildArrived_NoMessages(t *testing.T) {
	t.Parallel()
	if _, err := BuildArrived(live.ArrivedData{Count: 1}, DetailFull, "en", 0); err == nil {
		t.Error("an arrival without messages built a payload")
	}
}

func TestBuildArrived_FallsBackToEnglish(t *testing.T) {
	t.Parallel()
	got, err := BuildArrived(arrived(1, lunch), DetailNone, "xx", 0)
	if err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(got, &p); err != nil {
		t.Fatal(err)
	}
	if p.Title != "New mail" {
		t.Errorf("title = %q", p.Title)
	}
}

func TestBuildReauth(t *testing.T) {
	t.Parallel()
	got, err := BuildReauth("a1", "alice@example.com", "en", 2)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, `{"kind":"reauth","title":"Sign in again","body":"Sign in again to get mail notifications for alice@example.com","tag":"reauth:a1","badge":2,"open":null}`)
}

func assertJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	if string(got) != want {
		t.Errorf("payload\n got %s\nwant %s", got, want)
	}
}

func TestBuildArrived_SeveralFolders(t *testing.T) {
	t.Parallel()
	data := live.ArrivedData{Count: 2, Messages: []live.ArrivedMessage{
		{AccountID: "a1", Folder: "INBOX", UID: 9, UIDValidity: 1, From: live.Sender{Email: "bob@example.org"}},
		{AccountID: "a1", Folder: "Work", UID: 3, UIDValidity: 1, From: live.Sender{Email: "carol@example.net"}},
	}}
	raw, err := BuildArrived(data, DetailFull, "en", 1)
	if err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Open != nil {
		t.Errorf("open = %+v; want none when messages span folders", p.Open)
	}
}

func TestBuildNotice(t *testing.T) {
	t.Parallel()
	n := Notice{AccountID: "a1", Folder: "Scheduled", UID: 12, UIDValidity: 3, Subject: "Lunch on Friday?"}
	open := `"open":{"accountId":"a1","folder":"Scheduled","uid":12,"uidValidity":3}`
	tests := []struct {
		detail string
		want   string
	}{
		{DetailFull, `{"kind":"notice","title":"Not sent","body":"Lunch on Friday?","tag":"scheduled:a1:12","badge":1,` + open + `}`},
		{"", `{"kind":"notice","title":"Not sent","body":"Lunch on Friday?","tag":"scheduled:a1:12","badge":1,` + open + `}`},
		{DetailSender, `{"kind":"notice","title":"Not sent","tag":"scheduled:a1:12","badge":1,` + open + `}`},
		{DetailNone, `{"kind":"notice","title":"Not sent","tag":"scheduled:a1:12","badge":1,` + open + `}`},
	}
	for _, tt := range tests {
		t.Run(tt.detail, func(t *testing.T) {
			got, err := BuildNotice(n, tt.detail, "en", 1)
			if err != nil {
				t.Fatal(err)
			}
			assertJSON(t, got, tt.want)
		})
	}
}
