// Package auth issues and verifies the per-person API tokens (plan 5.3).
//
// A token is 256 random bits. Only its SHA-256 is stored: with that much
// entropy a fast hash is enough, and a leaked database yields no usable
// token.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
)

// prefix makes leaked tokens recognisable by secret scanners.
const prefix = "vg_"

var reToken = regexp.MustCompile(`^vg_([0-9a-f]{8})_([A-Za-z0-9_-]{43})$`)

// reName limits token names to something safe to print and log.
var reName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)

// ErrInvalidName is returned for unusable token names.
var ErrInvalidName = errors.New("auth: name must be 1 to 40 letters, digits, spaces, dots, dashes or underscores")

// Record is what the store keeps about a token.
type Record struct {
	ID      string
	Name    string
	Hash    []byte
	Created time.Time
	// LastUsedDay is a date (YYYY-MM-DD), not a timestamp: enough to spot an
	// unused token, too coarse to trace someone's activity.
	LastUsedDay string
	Revoked     bool
}

// Store is the persistence the verifier needs.
type Store interface {
	TokenByID(ctx context.Context, id string) (Record, bool, error)
	TouchToken(ctx context.Context, id, day string) error
}

// Executor tokens authenticate a remote executor to the central server. They
// have their own prefix and their record's name starts with executorMark, a
// string no person's token name can contain: a person's token never passes
// for an executor's and an executor's never runs a check.
const (
	executorPrefix = "vx_"
	executorMark   = "executor:"
)

var reExecutorToken = regexp.MustCompile(`^vx_([0-9a-f]{8})_([A-Za-z0-9_-]{43})$`)

// IsExecutor reports whether a record belongs to an executor.
func (r Record) IsExecutor() bool { return strings.HasPrefix(r.Name, executorMark) }

// Generate creates a new token. The plaintext is shown once and never stored.
func Generate(name string) (plaintext string, rec Record, err error) {
	return generate(name, prefix, "")
}

// GenerateExecutor creates the token of a remote executor.
func GenerateExecutor(name string) (plaintext string, rec Record, err error) {
	return generate(name, executorPrefix, executorMark)
}

func generate(name, prefix, mark string) (plaintext string, rec Record, err error) {
	name = strings.TrimSpace(name)
	if !reName.MatchString(name) {
		return "", Record{}, ErrInvalidName
	}
	id := make([]byte, 4)
	secret := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return "", Record{}, err
	}
	if _, err := rand.Read(secret); err != nil {
		return "", Record{}, err
	}
	rec = Record{ID: hex.EncodeToString(id), Name: mark + name, Created: time.Now().UTC()}
	plaintext = prefix + rec.ID + "_" + base64.RawURLEncoding.EncodeToString(secret)
	rec.Hash = hash(plaintext)
	return plaintext, rec, nil
}

func hash(plaintext string) []byte {
	sum := sha256.Sum256([]byte(plaintext))
	return sum[:]
}

// dummyHash is compared against when the token id is unknown, so that an
// unknown id and a wrong secret take the same path.
var dummyHash = hash("vigie-no-such-token")

// Verifier checks presented tokens.
type Verifier struct {
	Store Store
	// Now is the clock; defaults to time.Now.
	Now func() time.Time
}

// Verify returns the token id when plaintext is a valid, non-revoked token.
// Every failure looks the same to the caller.
func (v *Verifier) Verify(ctx context.Context, plaintext string) (id string, ok bool) {
	return v.verify(ctx, plaintext, reToken, false)
}

// VerifyExecutor is Verify for the token of a remote executor.
func (v *Verifier) VerifyExecutor(ctx context.Context, plaintext string) (id string, ok bool) {
	return v.verify(ctx, plaintext, reExecutorToken, true)
}

func (v *Verifier) verify(ctx context.Context, plaintext string, shape *regexp.Regexp, executor bool) (id string, ok bool) {
	m := shape.FindStringSubmatch(plaintext)
	if m == nil {
		return "", false
	}
	rec, found, err := v.Store.TokenByID(ctx, m[1])
	want := dummyHash
	if err == nil && found {
		want = rec.Hash
	}
	match := subtle.ConstantTimeCompare(hash(plaintext), want) == 1
	if err != nil || !found || !match || rec.Revoked || rec.IsExecutor() != executor {
		return "", false
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	if day := now().UTC().Format("2006-01-02"); day != rec.LastUsedDay {
		_ = v.Store.TouchToken(ctx, rec.ID, day) // best effort
	}
	return rec.ID, true
}

// Bearer extracts the token from an Authorization header value.
func Bearer(header string) (string, bool) {
	const scheme = "bearer "
	if len(header) <= len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return "", false
	}
	return strings.TrimSpace(header[len(scheme):]), true
}
