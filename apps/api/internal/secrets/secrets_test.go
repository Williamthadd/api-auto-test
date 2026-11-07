package secrets

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func b64(k []byte) string { return base64.StdEncoding.EncodeToString(k) }

func mustKeyring(t *testing.T, current uint16, keys map[uint16][]byte) *Keyring {
	t.Helper()
	kr, err := NewKeyring(current, keys)
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

func TestRoundTrip(t *testing.T) {
	kr := mustKeyring(t, 1, map[uint16][]byte{1: key(1)})
	aad := AAD("secret", 42)

	tests := []struct {
		name      string
		plaintext []byte
	}{
		{"empty", []byte{}},
		{"ascii", []byte("s3cr3t-token")},
		{"unicode", []byte("pässwörd 🔑")},
		{"binary", []byte{0, 1, 2, 255, 254}},
		{"max column size", bytes.Repeat([]byte("x"), 4096-TagSize)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := kr.Encrypt(tt.plaintext, aad)
			if err != nil {
				t.Fatal(err)
			}
			if s.KeyVersion != 1 || len(s.Nonce) != NonceSize || len(s.Ciphertext) != len(tt.plaintext)+TagSize {
				t.Fatalf("sealed = v%d nonce=%d ct=%d", s.KeyVersion, len(s.Nonce), len(s.Ciphertext))
			}
			if len(tt.plaintext) > 4 && bytes.Contains(s.Ciphertext, tt.plaintext) {
				t.Fatal("ciphertext contains plaintext")
			}
			got, err := kr.Decrypt(s, aad)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tt.plaintext) {
				t.Fatalf("round trip = %q, want %q", got, tt.plaintext)
			}
		})
	}
}

func TestNoncesAreUnique(t *testing.T) {
	kr := mustKeyring(t, 1, map[uint16][]byte{1: key(1)})
	seen := map[string]bool{}
	for range 1000 {
		s, err := kr.Encrypt([]byte("same"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if seen[string(s.Nonce)] {
			t.Fatal("nonce reused")
		}
		seen[string(s.Nonce)] = true
	}
}

func TestDecryptFailures(t *testing.T) {
	kr := mustKeyring(t, 1, map[uint16][]byte{1: key(1)})
	aad := AAD("secret", 1)
	good, err := kr.Encrypt([]byte("value"), aad)
	if err != nil {
		t.Fatal(err)
	}
	flip := func(b []byte) []byte {
		c := bytes.Clone(b)
		c[0] ^= 0xff
		return c
	}

	tests := []struct {
		name    string
		sealed  Sealed
		aad     []byte
		keyring *Keyring
		want    error
	}{
		{"other workspace (AAD)", good, AAD("secret", 2), kr, ErrDecrypt},
		{"other purpose (AAD)", good, AAD("dataset", 1), kr, ErrDecrypt},
		{"tampered ciphertext", Sealed{flip(good.Ciphertext), good.Nonce, 1}, aad, kr, ErrDecrypt},
		{"tampered nonce", Sealed{good.Ciphertext, flip(good.Nonce), 1}, aad, kr, ErrDecrypt},
		{"short nonce", Sealed{good.Ciphertext, good.Nonce[:4], 1}, aad, kr, ErrDecrypt},
		{"unknown version", Sealed{good.Ciphertext, good.Nonce, 9}, aad, kr, ErrUnknownKeyVersion},
		{"wrong key same version", good, aad, mustKeyring(t, 1, map[uint16][]byte{1: key(2)}), ErrDecrypt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.keyring.Decrypt(tt.sealed, tt.aad); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestRotation(t *testing.T) {
	aad := AAD("secret", 7)
	old := mustKeyring(t, 1, map[uint16][]byte{1: key(1)})
	sealedV1, err := old.Encrypt([]byte("rotate me"), aad)
	if err != nil {
		t.Fatal(err)
	}

	// New current key 2; key 1 kept to read old rows.
	kr := mustKeyring(t, 2, map[uint16][]byte{1: key(1), 2: key(2)})
	if !kr.NeedsRotation(sealedV1) {
		t.Fatal("v1 value should need rotation")
	}
	rotated, changed, err := kr.Rotate(sealedV1, aad)
	if err != nil || !changed {
		t.Fatalf("Rotate: changed=%v err=%v", changed, err)
	}
	if rotated.KeyVersion != 2 || kr.NeedsRotation(rotated) {
		t.Fatalf("rotated version = %d", rotated.KeyVersion)
	}
	again, changed, err := kr.Rotate(rotated, aad)
	if err != nil || changed || !bytes.Equal(again.Ciphertext, rotated.Ciphertext) {
		t.Fatalf("second Rotate should be a no-op: changed=%v err=%v", changed, err)
	}

	// After retiring key 1, the rotated value still decrypts.
	retired := mustKeyring(t, 2, map[uint16][]byte{2: key(2)})
	pt, err := retired.Decrypt(rotated, aad)
	if err != nil || string(pt) != "rotate me" {
		t.Fatalf("decrypt rotated = %q, %v", pt, err)
	}
	if _, err := retired.Decrypt(sealedV1, aad); !errors.Is(err, ErrUnknownKeyVersion) {
		t.Fatalf("v1 after retirement: %v", err)
	}
	// Rotation must not change the AAD binding.
	if _, _, err := kr.Rotate(sealedV1, AAD("secret", 8)); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("rotate with wrong AAD: %v", err)
	}
}

func TestParseKeyring(t *testing.T) {
	k1, k2, k3 := b64(key(1)), b64(key(2)), b64(key(3))
	tests := []struct {
		name     string
		current  string
		version  uint16
		previous string
		wantErr  string
		wantVers []uint16
	}{
		{name: "current only", current: k1, version: 1, wantVers: []uint16{1}},
		{name: "with previous", current: k3, version: 3, previous: " 1:" + k1 + " , 2:" + k2 + ",", wantVers: []uint16{1, 2, 3}},
		{name: "not base64", current: "!!!", version: 1, wantErr: "base64"},
		{name: "short key", current: b64([]byte("short")), version: 1, wantErr: "32 bytes"},
		{name: "version zero", current: k1, version: 0, wantErr: "start at 1"},
		{name: "malformed previous", current: k2, version: 2, previous: k1, wantErr: "look like"},
		{name: "previous duplicates current", current: k2, version: 2, previous: "2:" + k1, wantErr: "duplicates"},
		{name: "previous listed twice", current: k3, version: 3, previous: "1:" + k1 + ",1:" + k2, wantErr: "twice"},
		{name: "previous bad version", current: k3, version: 3, previous: "x:" + k1, wantErr: "integer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kr, err := ParseKeyring(tt.current, tt.version, tt.previous)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), k1) {
					t.Fatalf("error leaks key material: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if kr.CurrentVersion() != tt.version || len(kr.aeads) != len(tt.wantVers) {
				t.Fatalf("current=%d keys=%d", kr.CurrentVersion(), len(kr.aeads))
			}
		})
	}
}

func TestGenerateKey(t *testing.T) {
	a, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := GenerateKey()
	if a == b {
		t.Fatal("keys should differ")
	}
	if _, err := ParseKeyring(a, 1, ""); err != nil {
		t.Fatalf("generated key not accepted: %v", err)
	}
}
