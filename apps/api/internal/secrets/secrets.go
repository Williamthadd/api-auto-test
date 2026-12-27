// Package secrets encrypts values at rest with AES-256-GCM.
//
// A Keyring holds the current key (used for all new encryptions) plus any
// previous keys still needed to decrypt older rows. Every sealed value records
// the key version that produced it, so keys can be rotated by adding a new
// current key, re-encrypting rows (Rotate), then retiring the old key.
//
// Callers bind each ciphertext to its context with additional authenticated
// data (see AAD); a ciphertext copied to another workspace or purpose fails
// to decrypt.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Sizes.
const (
	KeySize   = 32 // AES-256
	NonceSize = 12 // standard GCM nonce
	TagSize   = 16
)

// Errors returned by the keyring. Decryption failures deliberately carry no
// detail about the key or ciphertext.
var (
	ErrUnknownKeyVersion = errors.New("secrets: unknown key version")
	ErrDecrypt           = errors.New("secrets: decryption failed")
)

// Sealed is an encrypted value as stored in the database.
type Sealed struct {
	Ciphertext []byte
	Nonce      []byte
	KeyVersion uint16
}

// Keyring encrypts with the current key and decrypts with any known key.
type Keyring struct {
	current uint16
	aeads   map[uint16]cipher.AEAD
}

// NewKeyring builds a keyring from raw 32-byte keys indexed by version.
// keys must contain the current version.
func NewKeyring(current uint16, keys map[uint16][]byte) (*Keyring, error) {
	if current == 0 {
		return nil, errors.New("secrets: key versions start at 1")
	}
	if _, ok := keys[current]; !ok {
		return nil, fmt.Errorf("secrets: current key version %d not provided", current)
	}
	kr := &Keyring{current: current, aeads: make(map[uint16]cipher.AEAD, len(keys))}
	for v, key := range keys {
		if v == 0 {
			return nil, errors.New("secrets: key versions start at 1")
		}
		if len(key) != KeySize {
			return nil, fmt.Errorf("secrets: key version %d must be %d bytes, got %d", v, KeySize, len(key))
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("secrets: key version %d: %w", v, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("secrets: key version %d: %w", v, err)
		}
		kr.aeads[v] = aead
	}
	return kr, nil
}

// ParseKeyring builds a keyring from configuration strings: the current key
// in standard base64, its version, and optional previous keys formatted as
// "version:base64[,version:base64...]".
func ParseKeyring(currentKeyB64 string, currentVersion uint16, previous string) (*Keyring, error) {
	keys := map[uint16][]byte{}
	cur, err := decodeKey(currentKeyB64)
	if err != nil {
		return nil, fmt.Errorf("current key: %w", err)
	}
	keys[currentVersion] = cur

	for entry := range strings.SplitSeq(previous, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		vs, kb64, ok := strings.Cut(entry, ":")
		if !ok {
			return nil, errors.New(`previous keys must look like "1:base64key,2:base64key"`)
		}
		v, err := strconv.ParseUint(strings.TrimSpace(vs), 10, 16)
		if err != nil || v == 0 {
			return nil, fmt.Errorf("previous key version %q must be an integer in 1..%d", vs, math.MaxUint16)
		}
		if uint16(v) == currentVersion {
			return nil, fmt.Errorf("previous key version %d duplicates the current version", v)
		}
		if _, dup := keys[uint16(v)]; dup {
			return nil, fmt.Errorf("previous key version %d listed twice", v)
		}
		k, err := decodeKey(kb64)
		if err != nil {
			return nil, fmt.Errorf("previous key version %d: %w", v, err)
		}
		keys[uint16(v)] = k
	}
	return NewKeyring(currentVersion, keys)
}

func decodeKey(b64 string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, errors.New("not valid standard base64")
	}
	if len(k) != KeySize {
		return nil, fmt.Errorf("must decode to %d bytes, got %d (generate one with `openssl rand -base64 32`)", KeySize, len(k))
	}
	return k, nil
}

// GenerateKey returns a new random key in standard base64.
func GenerateKey() (string, error) {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		return "", fmt.Errorf("secrets: generate key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(k), nil
}

// CurrentVersion is the key version used for new encryptions.
func (k *Keyring) CurrentVersion() uint16 { return k.current }

// AAD returns additional authenticated data binding a ciphertext to its
// purpose (e.g. "secret", "dataset") and owning workspace.
func AAD(purpose string, workspaceID uint64) []byte {
	return []byte("aat/v1/" + purpose + "/ws:" + strconv.FormatUint(workspaceID, 10))
}

// UserAAD is AAD for a value that belongs to a user instead of a workspace.
func UserAAD(purpose string, userID uint64) []byte {
	return []byte("aat/v1/" + purpose + "/user:" + strconv.FormatUint(userID, 10))
}

// Encrypt seals plaintext with the current key and a fresh random nonce.
func (k *Keyring) Encrypt(plaintext, aad []byte) (Sealed, error) {
	nonce := make([]byte, NonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, fmt.Errorf("secrets: nonce: %w", err)
	}
	ct := k.aeads[k.current].Seal(nil, nonce, plaintext, aad)
	return Sealed{Ciphertext: ct, Nonce: nonce, KeyVersion: k.current}, nil
}

// Decrypt opens a sealed value. It fails if the key version is unknown, the
// AAD differs, or the data was tampered with.
func (k *Keyring) Decrypt(s Sealed, aad []byte) ([]byte, error) {
	aead, ok := k.aeads[s.KeyVersion]
	if !ok {
		return nil, fmt.Errorf("%w: %d", ErrUnknownKeyVersion, s.KeyVersion)
	}
	if len(s.Nonce) != NonceSize {
		return nil, ErrDecrypt
	}
	pt, err := aead.Open(nil, s.Nonce, s.Ciphertext, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// NeedsRotation reports whether s was sealed with a key other than the current one.
func (k *Keyring) NeedsRotation(s Sealed) bool { return s.KeyVersion != k.current }

// Rotate re-encrypts s with the current key when it uses an older one.
// changed is false (and s is returned as-is) when no rotation was needed.
func (k *Keyring) Rotate(s Sealed, aad []byte) (out Sealed, changed bool, err error) {
	if !k.NeedsRotation(s) {
		return s, false, nil
	}
	pt, err := k.Decrypt(s, aad)
	if err != nil {
		return Sealed{}, false, err
	}
	defer clear(pt)
	out, err = k.Encrypt(pt, aad)
	if err != nil {
		return Sealed{}, false, err
	}
	return out, true, nil
}
