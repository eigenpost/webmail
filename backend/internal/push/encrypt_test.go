package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"testing"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return b
}

// The inputs and the expected body are RFC 8291 Appendix A, unchanged.
func TestEncryptRFC8291Vector(t *testing.T) {
	plaintext := []byte("When I grow up, I want to be a watermelon")
	asPriv := b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	uaPub := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	salt := b64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	auth := b64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"

	senderKey, err := ecdh.P256().NewPrivateKey(asPriv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt(plaintext, uaPub, auth, salt, senderKey, 0)
	if err != nil {
		t.Fatal(err)
	}
	if enc := base64.RawURLEncoding.EncodeToString(got); enc != want {
		t.Fatalf("body mismatch\n got %s\nwant %s", enc, want)
	}
}

// decryptForTest is the receiving side, written out independently so the
// padded form can be checked end to end.
func decryptForTest(t *testing.T, body []byte, uaKey *ecdh.PrivateKey, auth []byte) []byte {
	t.Helper()
	salt := body[:16]
	if rs := binary.BigEndian.Uint32(body[16:20]); rs != recordSize {
		t.Fatalf("rs = %d", rs)
	}
	idLen := int(body[20])
	senderPub, err := ecdh.P256().NewPublicKey(body[21 : 21+idLen])
	if err != nil {
		t.Fatal(err)
	}
	shared, err := uaKey.ECDH(senderPub)
	if err != nil {
		t.Fatal(err)
	}
	info := append([]byte("WebPush: info\x00"), uaKey.PublicKey().Bytes()...)
	info = append(info, senderPub.Bytes()...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	if err != nil {
		t.Fatal(err)
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	record, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(record) != paddedSize {
		t.Fatalf("record length = %d, want %d", len(record), paddedSize)
	}
	end := bytes.LastIndexByte(record, 0x02)
	if end < 0 {
		t.Fatal("no delimiter")
	}
	for _, b := range record[end+1:] {
		if b != 0 {
			t.Fatal("non-zero padding")
		}
	}
	return record[:end]
}

func subscription(t *testing.T) (*ecdh.PrivateKey, []byte) {
	t.Helper()
	ua, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return ua, auth
}

func TestEncryptPadsAndRoundTrips(t *testing.T) {
	ua, auth := subscription(t)
	for _, msg := range [][]byte{{}, []byte(`{"kind":"arrived"}`), bytes.Repeat([]byte("x"), MaxPayload)} {
		body, err := Encrypt(msg, ua.PublicKey().Bytes(), auth)
		if err != nil {
			t.Fatalf("len %d: %v", len(msg), err)
		}
		// Every body has the same length whatever the message length.
		if want := 16 + 4 + 1 + 65 + paddedSize + 16; len(body) != want {
			t.Fatalf("len %d: body %d bytes, want %d", len(msg), len(body), want)
		}
		if got := decryptForTest(t, body, ua, auth); !bytes.Equal(got, msg) {
			t.Fatalf("len %d: round trip mismatch", len(msg))
		}
	}
}

func TestEncryptFreshKeyAndSalt(t *testing.T) {
	ua, auth := subscription(t)
	a, err := Encrypt([]byte("hi"), ua.PublicKey().Bytes(), auth)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Encrypt([]byte("hi"), ua.PublicKey().Bytes(), auth)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a[:16], b[:16]) || bytes.Equal(a[21:86], b[21:86]) {
		t.Fatal("salt or sender key reused")
	}
}

func TestEncryptRejects(t *testing.T) {
	ua, auth := subscription(t)
	pub := ua.PublicKey().Bytes()
	tests := []struct {
		name      string
		plaintext []byte
		p256dh    []byte
		auth      []byte
		want      error
	}{
		{"short p256dh", []byte("x"), pub[:64], auth, ErrKeyLength},
		{"long p256dh", []byte("x"), append(append([]byte{}, pub...), 0), auth, ErrKeyLength},
		{"short auth", []byte("x"), pub, auth[:15], ErrKeyLength},
		{"long auth", []byte("x"), pub, append(append([]byte{}, auth...), 0), ErrKeyLength},
		{"too large", bytes.Repeat([]byte("x"), MaxPayload+1), pub, auth, ErrPayloadTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Encrypt(tt.plaintext, tt.p256dh, tt.auth); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
	bad := make([]byte, 65)
	bad[0] = 4
	if _, err := Encrypt([]byte("x"), bad, auth); err == nil {
		t.Fatal("point off the curve accepted")
	}
}
