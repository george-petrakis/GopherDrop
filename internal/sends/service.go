// Package sends implements creating, reading and checking sends. It is the
// single place that owns send semantics (limits, expiry, one-time burn,
// password rules, storage), so every transport is a thin adapter over it.
//
// Errors returned from this package never contain send hashes, passwords,
// plaintext, file names or file paths, because callers log them.
package sends

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/config"
)

// DefaultExpiry is the lifetime of a send when the caller does not choose one.
const DefaultExpiry = 24 * time.Hour

var (
	// ErrNotFound means the send does not exist, has expired or was already burned.
	ErrNotFound = errors.New("send not found or expired")
	// ErrForbidden means the send needs a password and none or a wrong one was given.
	ErrForbidden = errors.New("password required or incorrect")
	// ErrTooLarge means the payload exceeds the configured maximum size.
	ErrTooLarge = errors.New("payload too large")
	// ErrInvalid marks invalid caller input. It is always wrapped with a static reason.
	ErrInvalid = errors.New("invalid input")

	// errInconsistentRecord marks a stored send whose fields contradict its crypto format. It is an
	// internal error with static text and is never reported as ErrNotFound or ErrForbidden.
	errInconsistentRecord = errors.New("inconsistent send record")
)

// CreateInput describes a send to create. Type is "text" or "file".
// An ExpiresIn of zero selects DefaultExpiry.
type CreateInput struct {
	Type      string
	Data      []byte
	FileName  string
	Password  string
	OneTime   bool
	ExpiresIn time.Duration
}

// Created is the result of a successful Create.
type Created struct {
	Hash              string
	ExpiresAt         time.Time
	OneTime           bool
	PasswordProtected bool
}

// Retrieved is the decrypted content of a send. FileName is empty for text.
type Retrieved struct {
	Type     string
	Data     []byte
	FileName string
}

// Service creates and reads sends.
type Service struct {
	db        *gorm.DB
	secretKey []byte
	// legacySecret keys pre-1.3.0 sends without a password. It is never used for v2 or for writing.
	legacySecret []byte
	storagePath  string
	maxSize      int64
	now          func() time.Time
}

// New returns a Service backed by db. An empty cfg.StoragePath selects os.TempDir().
func New(cfg config.Config, db *gorm.DB) *Service {
	storagePath := cfg.StoragePath
	if strings.TrimSpace(storagePath) == "" {
		storagePath = os.TempDir()
	}
	return &Service{
		db:           db,
		secretKey:    []byte(cfg.SecretKey),
		legacySecret: []byte(cfg.LegacySecret()),
		storagePath:  storagePath,
		maxSize:      cfg.MaxFileSize,
		now:          time.Now,
	}
}

// Check reports whether the send needs a password. Missing and expired sends
// (which are deleted) return ErrNotFound. It never reads or burns the content.
func (s *Service) Check(_ context.Context, hash string) (bool, error) {
	m, err := s.load(hash)
	if err != nil {
		return false, err
	}
	return m.Password != "", nil
}

// stripPath unwraps *fs.PathError so file paths, which contain the send hash,
// never end up in an error that callers log.
func stripPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// envelopeAAD returns the additional authenticated data that binds a v2
// envelope to its send, so a blob copied to another row or to the other send
// type fails to open.
func envelopeAAD(sendType, hash string) []byte {
	return []byte("gopherdrop/v2|" + sendType + "|" + hash)
}
