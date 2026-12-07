package sends

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
	"github.com/kek-Sec/gopherdrop/internal/stats"
)

// Create validates in, encrypts the payload, stores it and records stats.
// A password is hashed with argon2id and the payload is sealed with
// AES-256-GCM under a key derived from it (or from the server secret when the
// send has no password).
// The password follows PasswordForCreate: it is trimmed, and a blank one is
// rejected with ErrInvalid.
// Rate limiting is a transport concern and is not applied here.
func (s *Service) Create(ctx context.Context, in CreateInput) (Created, error) {
	if in.Type != "text" && in.Type != "file" {
		return Created{}, fmt.Errorf("%w: unsupported send type", ErrInvalid)
	}
	if len(in.Data) == 0 {
		return Created{}, fmt.Errorf("%w: data must not be empty", ErrInvalid)
	}
	if int64(len(in.Data)) > s.maxSize {
		return Created{}, ErrTooLarge
	}
	if in.ExpiresIn < 0 {
		return Created{}, fmt.Errorf("%w: expiry must be positive", ErrInvalid)
	}
	expiresIn := in.ExpiresIn
	if expiresIn == 0 {
		expiresIn = DefaultExpiry
	}

	pw, err := PasswordForCreate(in.Password)
	if err != nil {
		return Created{}, err
	}

	hash, err := security.GenerateHash(16)
	if err != nil {
		return Created{}, fmt.Errorf("generate hash: %w", err)
	}

	ikm := s.secretKey
	storedPassword := ""
	if pw != "" {
		storedPassword, ikm, err = security.HashPassword(ctx, pw)
		if err != nil {
			return Created{}, fmt.Errorf("hash password: %w", err)
		}
	}

	enc, err := security.Seal(ikm, envelopeAAD(in.Type, hash), in.Data)
	if err != nil {
		return Created{}, fmt.Errorf("encrypt payload: %w", err)
	}

	expiresAt := s.now().Add(expiresIn)
	m := models.Send{
		Hash:         hash,
		Type:         in.Type,
		Password:     storedPassword,
		OneTime:      in.OneTime,
		ExpiresAt:    expiresAt,
		CryptoFormat: models.CryptoFormatV2,
	}

	if in.Type == "text" {
		m.Data = enc
	} else {
		if err := os.MkdirAll(s.storagePath, 0700); err != nil {
			return Created{}, fmt.Errorf("prepare storage: %w", stripPath(err))
		}
		fp := filepath.Join(s.storagePath, hash)
		if err := os.WriteFile(fp, []byte(enc), 0600); err != nil {
			return Created{}, fmt.Errorf("write send file: %w", stripPath(err))
		}
		m.FilePath = fp
		m.FileName = sanitizeFilename(in.FileName)
	}

	if err := s.db.Create(&m).Error; err != nil {
		if m.FilePath != "" {
			_ = os.Remove(m.FilePath)
		}
		return Created{}, fmt.Errorf("store send: %w", err)
	}

	stats.Record(s.db, in.Type, int64(len(in.Data)))

	return Created{
		Hash:              hash,
		ExpiresAt:         expiresAt.UTC(),
		OneTime:           in.OneTime,
		PasswordProtected: pw != "",
	}, nil
}
