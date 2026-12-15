// Package keys issues and checks the gateway's API keys (ADR-0003).
//
// A key is "hmg_" plus 256 random bits, shown once when issued. Only its
// SHA-256 hash is stored, so the table never holds a usable key; a fast
// hash is enough because the keys are long and random, not passwords. Each
// key also has a short public ID, which logs and the CLI use instead of the
// key itself.
package keys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// Prefix starts every key, so a leaked one is easy to recognise (and to
// scan for).
const Prefix = "hmg_"

// Record is what is stored about a key: never the key itself.
type Record struct {
	Hash      string    // hex SHA-256 of the key; the table's partition key
	ID        string    // public ID, e.g. "key_6f1c9a2b7d40"
	Owner     string    // who it was issued to
	CreatedAt time.Time //
	Disabled  bool      // revoked
}

// ErrNotFound means no key has that hash.
var ErrNotFound = errors.New("no such key")

// Store holds key records.
type Store interface {
	// Get returns the record for a key hash, or ErrNotFound.
	Get(ctx context.Context, hash string) (*Record, error)
	Put(ctx context.Context, r *Record) error
	List(ctx context.Context) ([]Record, error)
	// Revoke disables the key with this public ID.
	Revoke(ctx context.Context, id string) error
}

// New makes a key and its record. The key is returned once and never stored.
func New(owner string, now time.Time) (key string, r *Record) {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	key = Prefix + base64.RawURLEncoding.EncodeToString(secret)

	id := make([]byte, 6)
	_, _ = rand.Read(id)
	return key, &Record{Hash: Hash(key), ID: "key_" + hex.EncodeToString(id), Owner: owner, CreatedAt: now.UTC()}
}

// Hash is the stored form of a key.
func Hash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Well-formed reports whether s looks like a key: the prefix and 43
// base64url characters. Anything else is rejected without a lookup.
func WellFormed(s string) bool {
	rest, ok := strings.CutPrefix(s, Prefix)
	if !ok || len(rest) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	return err == nil && len(b) == 32
}

// Matches compares a key with a record in constant time, so the time taken
// says nothing about how much of the hash matched.
func Matches(key string, r *Record) bool {
	return subtle.ConstantTimeCompare([]byte(Hash(key)), []byte(r.Hash)) == 1
}
