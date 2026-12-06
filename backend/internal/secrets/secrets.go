// Package secrets seals the secrets Eigenpost stores (mail passwords, two-factor
// secrets, the push signing key) with a Tink AEAD keyset, so keys can be added,
// rotated and retired without hand-written cryptography.
//
// Every value is sealed with associated data naming where it lives, so a value
// copied to another row or column no longer opens. Values written before the
// keyset existed were sealed by the master key alone, with no associated data;
// the keyset carries that key as a RAW key and Open falls back to it until
// rotation has re-sealed them all.
package secrets

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"

	"github.com/tink-crypto/tink-go/v2/aead"
	"github.com/tink-crypto/tink-go/v2/aead/aesgcm"
	"github.com/tink-crypto/tink-go/v2/insecurecleartextkeyset"
	"github.com/tink-crypto/tink-go/v2/insecuresecretdataaccess"
	"github.com/tink-crypto/tink-go/v2/keyset"
	"github.com/tink-crypto/tink-go/v2/secretdata"
	"github.com/tink-crypto/tink-go/v2/tink"
)

// KeysetFileEnvVar names the cleartext JSON keyset file the server reads at start.
const KeysetFileEnvVar = "EIGENPOST_KEYSET_FILE"

// RawKeyID is what KeyIDOf reports for a value sealed by a RAW key: such values
// carry no key ID.
const RawKeyID = "raw"

// tinkPrefix is the first byte of a value sealed by a key with the TINK
// prefix; the next four bytes are the key ID.
const (
	tinkPrefix    = 0x01
	tinkPrefixLen = 5
)

var (
	// ErrOpen means no key in the keyring opened the value with its associated
	// data. It says nothing about the value, so it is safe to log.
	ErrOpen = errors.New("secrets: no key opens the value")
	// errNoAD guards against sealing a value that isn't bound to anywhere.
	errNoAD = errors.New("secrets: seal needs associated data")
)

// Column is one stored, sealed column. Its associated data names the table,
// the column and the row.
type Column struct {
	Table string
	Name  string
	// IDColumn is the row's key column, whose value goes in the associated data.
	IDColumn string
}

// AD is the associated data for the value in rowID's row: "<table>.<column>:<row id>".
func (c Column) AD(rowID string) []byte {
	return []byte(c.Table + "." + c.Name + ":" + rowID)
}

// String is "<table>.<column>", for messages.
func (c Column) String() string { return c.Table + "." + c.Name }

// Keyring seals with the keyset's primary key and opens with any of its keys.
// Its keyset can be replaced while it is in use (Replace), as when an
// administrator adds a key. It is safe for concurrent use.
type Keyring struct {
	current atomic.Pointer[keyring]
}

// keyring is one keyset, ready to use.
type keyring struct {
	handle  *keyset.Handle
	full    tink.AEAD
	raw     tink.AEAD // nil when the keyset has no RAW key
	primary uint32
	// tinkIDs are the IDs of the keys whose values carry their ID.
	tinkIDs map[uint32]bool
	// rawIDs are the IDs the keyset gives its RAW keys.
	rawIDs map[uint32]bool
}

// New wraps handle, which must hold AEAD keys and a primary.
func New(handle *keyset.Handle) (*Keyring, error) {
	k, err := build(handle)
	if err != nil {
		return nil, err
	}
	out := &Keyring{}
	out.current.Store(k)
	return out, nil
}

// Replace puts handle in use at once: new values are sealed with its
// primary, and values sealed by any of its keys open. It must hold every key
// that sealed a stored value.
func (k *Keyring) Replace(handle *keyset.Handle) error {
	next, err := build(handle)
	if err != nil {
		return err
	}
	k.current.Store(next)
	return nil
}

func build(handle *keyset.Handle) (*keyring, error) {
	if handle == nil {
		return nil, errors.New("secrets: no keyset")
	}
	full, err := aead.New(handle)
	if err != nil {
		return nil, fmt.Errorf("secrets: keyset: %w", err)
	}
	primary, err := handle.Primary()
	if err != nil {
		return nil, fmt.Errorf("secrets: keyset has no primary key: %w", err)
	}
	k := &keyring{handle: handle, full: full, primary: primary.KeyID(), tinkIDs: map[uint32]bool{}, rawIDs: map[uint32]bool{}}

	// The fallback for legacy values gets a keyset of its own holding only the
	// RAW keys, so it can't open a prefixed value without its associated data.
	rawOnly := keyset.NewManager()
	var rawPrimary uint32
	for i := range handle.Len() {
		e, err := handle.Entry(i)
		if err != nil {
			return nil, fmt.Errorf("secrets: keyset entry: %w", err)
		}
		if _, prefixed := e.Key().IDRequirement(); prefixed {
			k.tinkIDs[e.KeyID()] = true
			continue
		}
		k.rawIDs[e.KeyID()] = true
		if e.KeyStatus() != keyset.Enabled {
			continue
		}
		id, err := rawOnly.AddKey(e.Key())
		if err != nil {
			return nil, fmt.Errorf("secrets: raw key: %w", err)
		}
		rawPrimary = id
	}
	if rawPrimary != 0 {
		if err := rawOnly.SetPrimary(rawPrimary); err != nil {
			return nil, fmt.Errorf("secrets: raw keys: %w", err)
		}
		h, err := rawOnly.Handle()
		if err != nil {
			return nil, fmt.Errorf("secrets: raw keys: %w", err)
		}
		if k.raw, err = aead.New(h); err != nil {
			return nil, fmt.Errorf("secrets: raw keys: %w", err)
		}
	}
	return k, nil
}

// Seal encrypts plaintext under the primary key, bound to ad.
func (k *Keyring) Seal(plaintext, ad []byte) ([]byte, error) {
	if len(ad) == 0 {
		return nil, errNoAD
	}
	out, err := k.current.Load().full.Encrypt(plaintext, ad)
	if err != nil {
		return nil, fmt.Errorf("secrets: seal: %w", err)
	}
	return out, nil
}

// Open decrypts ciphertext sealed for ad. A value written before the keyset
// existed has no associated data, so when nothing opens it with ad, the RAW
// keys are tried without any.
func (k *Keyring) Open(ciphertext, ad []byte) ([]byte, error) {
	cur := k.current.Load()
	if plain, err := cur.full.Decrypt(ciphertext, ad); err == nil {
		return plain, nil
	}
	if cur.raw != nil {
		if plain, err := cur.raw.Decrypt(ciphertext, nil); err == nil {
			return plain, nil
		}
	}
	return nil, ErrOpen
}

// PrimaryID is the ID of the key new values are sealed with.
func (k *Keyring) PrimaryID() uint32 { return k.current.Load().primary }

// Handle is the keyset the keyring was built from.
func (k *Keyring) Handle() *keyset.Handle { return k.current.Load().handle }

// IsRaw reports whether id names one of the keyset's RAW keys.
func (k *Keyring) IsRaw(id uint32) bool { return k.current.Load().rawIDs[id] }

// KeyIDOf names the key that sealed ciphertext: its decimal key ID, or
// RawKeyID for a value without a key ID. A RAW value starts with a random
// nonce, so one could in theory look like a prefix; it is only taken as one
// when the ID is a prefixed key in this keyset, which a random nonce matches
// about once in 2^40 values.
func (k *Keyring) KeyIDOf(ciphertext []byte) string {
	if len(ciphertext) > tinkPrefixLen && ciphertext[0] == tinkPrefix {
		id := binary.BigEndian.Uint32(ciphertext[1:tinkPrefixLen])
		if k.current.Load().tinkIDs[id] {
			return FormatKeyID(id)
		}
	}
	return RawKeyID
}

// FormatKeyID is how key IDs are shown and typed: decimal.
func FormatKeyID(id uint32) string { return strconv.FormatUint(uint64(id), 10) }

// ParseKeyID reverses FormatKeyID.
func ParseKeyID(s string) (uint32, error) {
	id, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("secrets: %q is not a key ID", s)
	}
	return uint32(id), nil
}

// gcmParameters is AES-256-GCM with a 12-byte nonce and a 16-byte tag: the
// layout the master key's values always had.
func gcmParameters(variant aesgcm.Variant) (*aesgcm.Parameters, error) {
	p, err := aesgcm.NewParameters(aesgcm.ParametersOpts{KeySizeInBytes: 32, IVSizeInBytes: 12, TagSizeInBytes: 16, Variant: variant})
	if err != nil {
		return nil, fmt.Errorf("secrets: key parameters: %w", err)
	}
	return p, nil
}

// AddPrimary adds a fresh AES-256-GCM key with the TINK prefix to m and makes
// it the primary.
func AddPrimary(m *keyset.Manager) (uint32, error) {
	p, err := gcmParameters(aesgcm.VariantTink)
	if err != nil {
		return 0, err
	}
	id, err := m.AddNewKeyFromParameters(p)
	if err != nil {
		return 0, fmt.Errorf("secrets: new key: %w", err)
	}
	if err := m.SetPrimary(id); err != nil {
		return 0, fmt.Errorf("secrets: new key: %w", err)
	}
	return id, nil
}

// AddRaw adds masterKey to m as an AES-256-GCM RAW key, which opens the
// values sealed before the keyset existed.
func AddRaw(m *keyset.Manager, masterKey []byte) (uint32, error) {
	if len(masterKey) != 32 {
		return 0, errors.New("secrets: the master key must be 32 bytes")
	}
	p, err := gcmParameters(aesgcm.VariantNoPrefix)
	if err != nil {
		return 0, err
	}
	key, err := aesgcm.NewKey(secretdata.NewBytesFromData(masterKey, insecuresecretdataaccess.Token{}), 0, p)
	if err != nil {
		return 0, fmt.Errorf("secrets: raw key: %w", err)
	}
	id, err := m.AddKey(key)
	if err != nil {
		return 0, fmt.Errorf("secrets: raw key: %w", err)
	}
	return id, nil
}

// InitKeyset builds the first keyset: masterKey as a RAW key, so every value
// stored so far still opens, and a fresh primary for everything sealed from
// now on.
func InitKeyset(masterKey []byte) (handle *keyset.Handle, rawID, primaryID uint32, err error) {
	m := keyset.NewManager()
	if rawID, err = AddRaw(m, masterKey); err != nil {
		return nil, 0, 0, err
	}
	if primaryID, err = AddPrimary(m); err != nil {
		return nil, 0, 0, err
	}
	if handle, err = m.Handle(); err != nil {
		return nil, 0, 0, fmt.Errorf("secrets: keyset: %w", err)
	}
	return handle, rawID, primaryID, nil
}

// Generate builds a keyset with one fresh primary key and nothing else.
func Generate() (*keyset.Handle, error) {
	m := keyset.NewManager()
	if _, err := AddPrimary(m); err != nil {
		return nil, err
	}
	h, err := m.Handle()
	if err != nil {
		return nil, fmt.Errorf("secrets: keyset: %w", err)
	}
	return h, nil
}

// DataDirEnvVar names the folder the server keeps its own files in.
const DataDirEnvVar = "EIGENPOST_DATA_DIR"

// KeysetName is the keyset's file name in the data folder.
const KeysetName = "keyset.json"

// Path is where the keyset is: the file EIGENPOST_KEYSET_FILE names, else
// keyset.json in EIGENPOST_DATA_DIR; "" when neither is set.
func Path() string {
	if path := os.Getenv(KeysetFileEnvVar); path != "" {
		return path
	}
	if dir := os.Getenv(DataDirEnvVar); dir != "" {
		return filepath.Join(dir, KeysetName)
	}
	return ""
}

// FromEnv loads the keyring from the file Path names.
func FromEnv() (*Keyring, error) {
	path := Path()
	if path == "" {
		return nil, fmt.Errorf("secrets: neither %s nor %s is set; create the keyset with `server keys init --out <file>`", KeysetFileEnvVar, DataDirEnvVar)
	}
	return LoadFile(path)
}

// LoadFile reads the keyring from a cleartext JSON keyset file.
func LoadFile(path string) (*Keyring, error) {
	h, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	k, err := New(h)
	if err != nil {
		// Tink's error can quote what the file holds; leave it out.
		return nil, fmt.Errorf("secrets: keyset file %s holds no usable AEAD keyset", path)
	}
	return k, nil
}

// ReadFile reads a cleartext JSON keyset. The parser's own error is left out:
// it can quote the file, which holds the keys.
func ReadFile(path string) (*keyset.Handle, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("secrets: keyset file %s does not exist", path)
		}
		return nil, fmt.Errorf("secrets: keyset file %s can't be read", path)
	}
	h, err := insecurecleartextkeyset.Read(keyset.NewJSONReader(bytes.NewReader(data)))
	if err != nil {
		return nil, fmt.Errorf("secrets: keyset file %s is not a valid keyset", path)
	}
	return h, nil
}

// encode renders h as cleartext JSON.
func encode(h *keyset.Handle) ([]byte, error) {
	var buf bytes.Buffer
	if err := insecurecleartextkeyset.Write(h, keyset.NewJSONWriter(&buf)); err != nil {
		return nil, fmt.Errorf("secrets: encode keyset: %w", err)
	}
	return buf.Bytes(), nil
}

// CreateFile writes h to a new file at path, readable by its owner only. An
// existing file is never overwritten: it may hold the only copy of a key.
func CreateFile(path string, h *keyset.Handle) (err error) {
	data, err := encode(h)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("secrets: %s already exists", path)
		}
		return fmt.Errorf("secrets: create %s: %w", path, err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("secrets: write %s: %w", path, cerr)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("secrets: write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("secrets: write %s: %w", path, err)
	}
	return nil
}

// ReplaceFile writes h over the keyset at path. It writes a new file beside it
// and renames it into place, so a crash leaves the old keyset or the new one,
// never half of either. The new file is readable by its owner only, as
// os.CreateTemp makes it.
func ReplaceFile(path string, h *keyset.Handle) error {
	data, err := encode(h)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".keyset-*")
	if err != nil {
		return fmt.Errorf("secrets: replace %s: %w", path, err)
	}
	tmpName := tmp.Name()
	fail := func(cause error) error {
		errs := []error{fmt.Errorf("secrets: replace %s: %w", path, cause)}
		if cerr := tmp.Close(); cerr != nil && !errors.Is(cerr, os.ErrClosed) {
			errs = append(errs, cerr)
		}
		if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			errs = append(errs, rmErr)
		}
		return errors.Join(errs...)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fail(err)
	}
	return nil
}
