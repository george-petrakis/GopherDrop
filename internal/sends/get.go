package sends

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
)

// Get returns the decrypted send for hash. Missing, expired and burned sends
// return ErrNotFound (expired ones are deleted). A password-protected send
// with a missing or wrong password returns ErrForbidden before any blob is
// read or decrypted, so responses never reveal which part failed. A send
// without a password ignores any supplied password.
//
// The cipher is selected by the row's persisted CryptoFormat, never by the
// blob: the v2 format is AES-256-GCM and must authenticate, the legacy
// formats are unauthenticated AES-CFB. A blob that does not match its row's
// format (for example a stripped "v2:" prefix) is an internal error instead
// of being decrypted with the wrong cipher. A one-time send is burned
// atomically: of several concurrent readers exactly one succeeds. All checks
// and the decryption happen before the burn, so a failed read never destroys
// a send.
func (s *Service) Get(ctx context.Context, hash, password string) (Retrieved, error) {
	password = PasswordForRead(password)

	m, err := s.load(hash)
	if err != nil {
		return Retrieved{}, err
	}

	k, err := s.authorize(ctx, m, password)
	if err != nil {
		return Retrieved{}, err
	}

	blob, err := s.readBlob(m)
	if err != nil {
		return Retrieved{}, err
	}

	plain, err := s.decrypt(m, k, blob)
	if err != nil {
		return Retrieved{}, err
	}

	if m.OneTime {
		res := s.db.Where("hash = ?", m.Hash).Delete(&models.Send{})
		if res.Error != nil {
			return Retrieved{}, fmt.Errorf("burn send: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return Retrieved{}, ErrNotFound
		}
		s.removeFile(m)
	}

	out := Retrieved{Type: m.Type, Data: plain}
	if m.Type != "text" {
		out.FileName = m.FileName
	}
	return out, nil
}

// readBlob returns the stored ciphertext of m, from the row for text sends and
// from disk for file sends. If the file is gone because a concurrent reader
// just burned this one-time send, the row is gone too and the result is
// ErrNotFound. A file that is missing while the row still exists is a storage
// error.
func (s *Service) readBlob(m models.Send) (string, error) {
	if m.Type == "text" {
		return m.Data, nil
	}
	raw, err := os.ReadFile(m.FilePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if _, loadErr := s.load(m.Hash); errors.Is(loadErr, ErrNotFound) {
				return "", ErrNotFound
			}
		}
		return "", fmt.Errorf("read send file: %w", stripPath(err))
	}
	return string(raw), nil
}

// decrypt opens blob with the cipher that m's CryptoFormat names. It first
// checks that the blob has the shape that format requires.
func (s *Service) decrypt(m models.Send, k keys, blob string) ([]byte, error) {
	isV2 := m.CryptoFormat == models.CryptoFormatV2
	if security.IsEnvelope(blob) != isV2 {
		return nil, errInconsistentRecord
	}
	if isV2 {
		plain, err := security.Open(k.ikm, envelopeAAD(m.Type, m.Hash), blob)
		if err != nil {
			return nil, fmt.Errorf("decrypt send: %w", err)
		}
		return plain, nil
	}
	return decryptLegacy(blob, k.legacyKey)
}

// load fetches a send by hash, deleting and hiding it when expired.
func (s *Service) load(hash string) (models.Send, error) {
	var m models.Send
	res := s.db.First(&m, "hash = ?", hash)
	if res.RecordNotFound() {
		return models.Send{}, ErrNotFound
	}
	if res.Error != nil {
		return models.Send{}, fmt.Errorf("load send: %w", res.Error)
	}

	if s.now().After(m.ExpiresAt) {
		s.removeFile(m)
		s.db.Where("hash = ?", m.Hash).Delete(&models.Send{})
		return models.Send{}, ErrNotFound
	}
	return m, nil
}

// removeFile deletes the on-disk blob of a file send, ignoring errors.
func (s *Service) removeFile(m models.Send) {
	if m.Type == "file" && m.FilePath != "" {
		_ = os.Remove(m.FilePath)
	}
}

// keys is the key material authorize derives for a send: ikm for the v2
// format, legacyKey for the legacy AES-CFB formats. Only one is set.
type keys struct {
	ikm       []byte
	legacyKey []byte
}

// authorize applies the password rules of m's CryptoFormat and returns the key
// material to decrypt it. Wrong or missing passwords are ErrForbidden and are
// decided here, before any blob access. A password field that does not fit the
// format, or an unknown format, is errInconsistentRecord.
func (s *Service) authorize(ctx context.Context, m models.Send, password string) (keys, error) {
	switch m.CryptoFormat {
	case models.CryptoFormatV2:
		if m.Password == "" {
			return keys{ikm: s.secretKey}, nil
		}
		if !security.IsPasswordHash(m.Password) {
			return keys{}, errInconsistentRecord
		}
		ikm, err := verifyStored(ctx, m.Password, password)
		return keys{ikm: ikm}, err

	case models.CryptoFormatLegacy:
		if m.Password == "" {
			return keys{legacyKey: legacyKey("", s.legacySecret)}, nil
		}
		// The stored value is a plaintext password even when it looks like a
		// hash: only the format column says otherwise.
		if password == "" || !legacyPasswordMatches(m.Password, password) {
			return keys{}, ErrForbidden
		}
		return keys{legacyKey: legacyKey(password, s.legacySecret)}, nil

	case models.CryptoFormatLegacyHashed:
		if !security.IsPasswordHash(m.Password) {
			return keys{}, errInconsistentRecord
		}
		if _, err := verifyStored(ctx, m.Password, password); err != nil {
			return keys{}, err
		}
		return keys{legacyKey: legacyKey(password, s.legacySecret)}, nil

	default:
		return keys{}, errInconsistentRecord
	}
}

// verifyStored checks password against an argon2id verifier and returns the
// derived key material. A missing or wrong password is ErrForbidden.
func verifyStored(ctx context.Context, encoded, password string) ([]byte, error) {
	if password == "" {
		return nil, ErrForbidden
	}
	ikm, ok, err := security.VerifyPassword(ctx, password, encoded)
	if err != nil {
		return nil, fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return nil, ErrForbidden
	}
	return ikm, nil
}
