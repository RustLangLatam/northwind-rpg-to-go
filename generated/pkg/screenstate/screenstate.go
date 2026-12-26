// Package screenstate seals the opaque state a stateless IBM i screen service hands to
// its client (the `screen_state` string and page tokens) so the client cannot change it
// (ADR-0072 amendment 8). The client sends the string back on the next call; without the
// key it can neither forge a state nor edit one it holds: hidden keys, the mode, the
// record an option chose and the Resume stack stay what the service wrote.
//
// Envelope: version byte | JSON payload | HMAC-SHA256 over the two, base64url without
// padding. The state is signed, not encrypted: it is readable by the client, so it holds
// nothing the client may not see. A sealed state is also not bound to a user, a call or a
// time: replaying an older one the client once received is possible, which is why a
// record the program rewrites is re-checked against the database (see ConflictMessage).
//
// Pure Go, standard library only, no cgo.
package screenstate

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// EnvKey is the variable ConfigFromEnv reads: the base64 of at least MinKeyLen bytes.
	EnvKey = "SCREEN_STATE_KEY"
	// MinKeyLen is the shortest key accepted, in bytes.
	MinKeyLen = 32
	// MaxEncodedLen is the longest sealed string, refused on both sides.
	MaxEncodedLen = 16 << 10

	version byte = 1

	// ConflictMessage is the message line shown when a rewrite or delete finds the record
	// changed or gone since the screen showed it. A declared deviation from the 5250,
	// where the second job would have waited for the first job's record lock.
	ConflictMessage = "CPF5027-equivalent: record changed by another job since it was shown; displayed again"
)

var (
	// ErrEmpty: the string is empty, which is the program's start state. Open returns it
	// with the zero value; the caller decides, and any other error is never a start state.
	ErrEmpty = errors.New("screenstate: empty state")
	// ErrTampered: the string is not a state this key sealed (bad encoding, bad MAC, wrong shape).
	ErrTampered = errors.New("screenstate: state was not sealed by this service or was changed")
	// ErrTooLarge: the encoded state is over MaxEncodedLen.
	ErrTooLarge = errors.New("screenstate: state too large")
	// ErrVersion: the envelope version is not one this build reads.
	ErrVersion = errors.New("screenstate: unknown state version")
	// ErrKey: no usable key. A zero Config fails closed with it.
	ErrKey = errors.New("screenstate: no usable key")
)

// Config holds the sealing key. The zero value has no key and refuses everything.
type Config struct{ key []byte }

// New builds a Config from a key of at least MinKeyLen bytes (copied).
func New(key []byte) (Config, error) {
	if len(key) < MinKeyLen {
		return Config{}, fmt.Errorf("%w: need at least %d bytes", ErrKey, MinKeyLen)
	}
	return Config{key: append([]byte(nil), key...)}, nil
}

// ConfigFromEnv reads SCREEN_STATE_KEY (pass os.Getenv). A missing, blank, undecodable or
// short key is an error, so a service cannot start with a state anyone can forge. No
// error carries the value.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		return Config{}, errors.New("screenstate: no environment reader: ConfigFromEnv needs os.Getenv or an equivalent")
	}
	v := strings.TrimSpace(getenv(EnvKey))
	if v == "" {
		return Config{}, fmt.Errorf("screenstate: %s is not set (base64 of at least %d random bytes)", EnvKey, MinKeyLen)
	}
	var key []byte
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(v); err == nil {
			key = b
			break
		}
	}
	if key == nil {
		return Config{}, fmt.Errorf("screenstate: %s is not base64 (or is still the SET_ME placeholder of .env.example)", EnvKey)
	}
	c, err := New(key)
	if err != nil {
		return Config{}, fmt.Errorf("screenstate: %s decodes to fewer than %d bytes", EnvKey, MinKeyLen)
	}
	return c, nil
}

// String and GoString never show the key.
func (Config) String() string   { return "screenstate.Config{key: redacted}" }
func (Config) GoString() string { return "screenstate.Config{key: redacted}" }

func (c Config) mac(body []byte) []byte {
	h := hmac.New(sha256.New, c.key)
	h.Write(body)
	return h.Sum(nil)
}

// Seal encodes v as JSON and returns the sealed string. v is a typed value of the
// service's own (a struct); a result over MaxEncodedLen is ErrTooLarge.
func Seal[T any](c Config, v T) (string, error) {
	if len(c.key) < MinKeyLen {
		return "", ErrKey
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("screenstate: encode: %w", err)
	}
	if base64.RawURLEncoding.EncodedLen(1+len(payload)+sha256.Size) > MaxEncodedLen {
		return "", ErrTooLarge
	}
	body := append([]byte{version}, payload...)
	return base64.RawURLEncoding.EncodeToString(append(body, c.mac(body)...)), nil
}

// Open verifies s and decodes it into a T. "" is ErrEmpty (the start state). Anything
// else that fails is an error the service answers as an error, never as the start state.
func Open[T any](c Config, s string) (T, error) {
	var zero T
	if len(c.key) < MinKeyLen {
		return zero, ErrKey
	}
	if s == "" {
		return zero, ErrEmpty
	}
	if len(s) > MaxEncodedLen {
		return zero, ErrTooLarge
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(raw) < 1+sha256.Size {
		return zero, ErrTampered
	}
	body, tag := raw[:len(raw)-sha256.Size], raw[len(raw)-sha256.Size:]
	if body[0] != version {
		return zero, ErrVersion
	}
	if !hmac.Equal(tag, c.mac(body)) {
		return zero, ErrTampered
	}
	// UseNumber: a number that lands in an any field stays an exact json.Number, never a
	// float64 (the decimal gate keeps floats out of COBOL services).
	dec := json.NewDecoder(bytes.NewReader(body[1:]))
	dec.UseNumber()
	var v T
	if err := dec.Decode(&v); err != nil || dec.More() {
		return zero, ErrTampered
	}
	return v, nil
}
