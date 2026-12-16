package store

import (
	"bytes"
	"testing"
)

func TestNewRecoveryKeyLength(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	if len(key) != RecoveryKeySize {
		t.Fatalf("recovery key length mismatch: got %d, want %d", len(key), RecoveryKeySize)
	}

	other, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	if bytes.Equal(key, other) {
		t.Fatal("expected distinct recovery keys")
	}
}

func TestWrapUnwrapSecretRoundTrip(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	plaintext := []byte("escrowed-recovery-material")

	blob, err := WrapSecret(key, plaintext)
	if err != nil {
		t.Fatalf("WrapSecret returned error: %v", err)
	}
	if bytes.Contains(blob, plaintext) {
		t.Fatal("expected ciphertext not to contain plaintext")
	}
	if len(blob) <= nonceSize {
		t.Fatalf("expected nonce plus ciphertext, got %d bytes", len(blob))
	}

	got, err := UnwrapSecret(key, blob)
	if err != nil {
		t.Fatalf("UnwrapSecret returned error: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("plaintext mismatch: got %q, want %q", got, plaintext)
	}
}

func TestWrapSecretRejectsInvalidKeyLength(t *testing.T) {
	for _, size := range []int{0, 16, 31, 33, 64} {
		if _, err := WrapSecret(make([]byte, size), []byte("data")); err == nil {
			t.Fatalf("WrapSecret expected error for %d-byte key", size)
		}
		if _, err := UnwrapSecret(make([]byte, size), make([]byte, 64)); err == nil {
			t.Fatalf("UnwrapSecret expected error for %d-byte key", size)
		}
	}
}

func TestUnwrapSecretFailsWithWrongKey(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	blob, err := WrapSecret(key, []byte("secret"))
	if err != nil {
		t.Fatalf("WrapSecret returned error: %v", err)
	}

	wrong, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	if _, err := UnwrapSecret(wrong, blob); err == nil {
		t.Fatal("UnwrapSecret expected error for wrong key")
	}
}

func TestUnwrapSecretFailsOnTamperedCiphertext(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	blob, err := WrapSecret(key, []byte("secret"))
	if err != nil {
		t.Fatalf("WrapSecret returned error: %v", err)
	}

	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := UnwrapSecret(key, tampered); err == nil {
		t.Fatal("UnwrapSecret expected error for tampered ciphertext")
	}
}

func TestUnwrapSecretFailsOnTruncatedBlob(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatalf("NewRecoveryKey returned error: %v", err)
	}
	blob, err := WrapSecret(key, []byte("secret"))
	if err != nil {
		t.Fatalf("WrapSecret returned error: %v", err)
	}

	for _, size := range []int{0, 1, nonceSize - 1, nonceSize, len(blob) - 1} {
		if _, err := UnwrapSecret(key, blob[:size]); err == nil {
			t.Fatalf("UnwrapSecret expected error for %d-byte blob", size)
		}
	}
}
