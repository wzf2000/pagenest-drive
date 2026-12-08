package util

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestEXTSecureRandomStringFormatAndRejection(t *testing.T) {
	// Out-of-range samples must be rejected, not folded into the alphabet.
	got, err := secureRandomString(bytes.NewReader([]byte{255, 63, 62, 0, 61, 10, 35, 36}), 5)
	if err != nil || got != "1ZazA" {
		t.Fatalf("unexpected deterministic alphabet mapping: %q, %v", got, err)
	}
	for _, length := range []int{32, 64, 256} {
		value, err := SecureRandomString(length)
		if err != nil || len(value) != length {
			t.Fatalf("wrong secret length %d or entropy failure: %v", len(value), err)
		}
		for _, c := range value {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				t.Fatal("secret is not base62")
			}
		}
	}
}

func TestEXTSecureRandomStringFailsWithoutPartialSecret(t *testing.T) {
	got, err := secureRandomString(bytes.NewReader([]byte{0}), 2)
	if got != "" || !errors.Is(err, io.EOF) {
		t.Fatalf("wanted entropy error and no partial secret, got length %d, err %v", len(got), err)
	}
}
