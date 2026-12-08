package util

import (
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
)

const secureRandomAlphabet = "1234567890abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// SecureRandomString generates a secret with the historical base62 format
// using OS entropy. It returns no partial secret if entropy is unavailable.
func SecureRandomString(n int) (string, error) {
	return secureRandomString(rand.Reader, n)
}

// MustSecureRandomString is for bootstrap defaults that cannot return an error.
// An entropy failure aborts initialization rather than substituting a weak key.
func MustSecureRandomString(n int) string {
	secret, err := SecureRandomString(n)
	if err != nil {
		panic(err)
	}
	return secret
}

func secureRandomString(reader io.Reader, n int) (string, error) {
	if n < 0 {
		return "", fmt.Errorf("secure random string length must not be negative")
	}
	alphabetSize := big.NewInt(int64(len(secureRandomAlphabet)))
	secret := make([]byte, n)
	for i := range secret {
		index, err := rand.Int(reader, alphabetSize)
		if err != nil {
			return "", fmt.Errorf("failed to read secure entropy: %w", err)
		}
		secret[i] = secureRandomAlphabet[index.Int64()]
	}
	return string(secret), nil
}
