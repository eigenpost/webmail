package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// recordSize is the rs field of the aes128gcm header. A push message is
	// a single record, so this only has to be larger than what we send.
	recordSize = 4096
	// paddedSize is the length every record's plaintext is padded to,
	// delimiter included, so the size of the encrypted body says nothing
	// about how long a subject or sender name was.
	paddedSize = 1024
	// MaxPayload is the largest plaintext Encrypt accepts: the padded size
	// less the one-byte delimiter.
	MaxPayload = paddedSize - 1

	p256dhLen = 65
	authLen   = 16
	saltLen   = 16
	tagLen    = 16
)

var (
	ErrKeyLength       = errors.New("push: subscription key has the wrong length")
	ErrPayloadTooLarge = errors.New("push: payload too large")
)

// Encrypt seals plaintext for one browser subscription as an RFC 8291
// aes128gcm body. Each call uses a fresh sender key and salt, as the
// standard requires.
func Encrypt(plaintext, p256dh, auth []byte) ([]byte, error) {
	senderKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("push: sender key: %w", err)
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("push: salt: %w", err)
	}
	return encrypt(plaintext, p256dh, auth, salt, senderKey, paddedSize)
}

// encrypt is Encrypt with the random inputs and the padding target passed
// in, so the published test vector (which pads nothing) can be reproduced.
// padTo is the total length of plaintext, delimiter and zero padding; zero
// means just the delimiter.
func encrypt(plaintext, p256dh, auth, salt []byte, senderKey *ecdh.PrivateKey, padTo int) ([]byte, error) {
	if len(p256dh) != p256dhLen || len(auth) != authLen {
		return nil, ErrKeyLength
	}
	if len(salt) != saltLen {
		return nil, fmt.Errorf("push: salt must be %d bytes", saltLen)
	}
	recordLen := len(plaintext) + 1
	if padTo > 0 {
		if recordLen > padTo {
			return nil, ErrPayloadTooLarge
		}
		recordLen = padTo
	}
	if recordLen+tagLen > recordSize {
		return nil, ErrPayloadTooLarge
	}

	uaKey, err := ecdh.P256().NewPublicKey(p256dh)
	if err != nil {
		return nil, fmt.Errorf("push: subscription key: %w", err)
	}
	shared, err := senderKey.ECDH(uaKey)
	if err != nil {
		return nil, fmt.Errorf("push: key agreement: %w", err)
	}
	senderPub := senderKey.PublicKey().Bytes()

	// The auth secret and both public keys go into the first derivation,
	// binding the content key to this subscription and this sender key.
	keyInfo := make([]byte, 0, 14+2*p256dhLen)
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, p256dh...)
	keyInfo = append(keyInfo, senderPub...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(keyInfo), 32)
	if err != nil {
		return nil, fmt.Errorf("push: derive ikm: %w", err)
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, fmt.Errorf("push: derive prk: %w", err)
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, fmt.Errorf("push: derive key: %w", err)
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, fmt.Errorf("push: derive nonce: %w", err)
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, fmt.Errorf("push: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("push: gcm: %w", err)
	}

	// RFC 8188 padding: the 0x02 delimiter marks the last record, and the
	// zeros after it are dropped by the receiver.
	record := make([]byte, recordLen)
	copy(record, plaintext)
	record[len(plaintext)] = 0x02

	header := make([]byte, 0, saltLen+4+1+len(senderPub))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	header = append(header, byte(len(senderPub)))
	header = append(header, senderPub...)

	// The sequence number of the only record is zero, so its nonce is the
	// derived nonce unchanged.
	return gcm.Seal(header, nonce, record, nil), nil
}
