package sends

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
)

// Get returns the decrypted send for hash. Missing, expired and burned sends
// return ErrNotFound (expired ones are deleted). A password-protected send
// with a missing or wrong password returns ErrForbidden before any decryption,
// so responses never reveal which part failed. A send without a password
// ignores any supplied password. Both the v2 (AES-GCM) and the legacy
// (AES-CFB) formats are readable. A one-time send is burned atomically: of
// several concurrent readers exactly one succeeds. Decryption happens before
// the burn, so a failed decrypt never destroys a send.
func (s *Service) Get(ctx context.Context, hash, password string) (Retrieved, error) {
	m, err := s.load(hash)
	if err != nil {
		return Retrieved{}, err
	}

	ikm, legacyPlaintext, err := s.authorize(ctx, m, password)
	if err != nil {
		return Retrieved{}, err
	}

	blob := m.Data
	if m.Type != "text" {
		raw, err := os.ReadFile(m.FilePath)
		if err != nil {
			return Retrieved{}, fmt.Errorf("read send file: %w", stripPath(err))
		}
		blob = string(raw)
	}

	var plain []byte
	switch {
	case security.IsEnvelope(blob):
		if legacyPlaintext {
			return Retrieved{}, errors.New("inconsistent send record")
		}
		plain, err = security.Open(ikm, envelopeAAD(m.Type, m.Hash), blob)
		if err != nil {
			return Retrieved{}, fmt.Errorf("decrypt send: %w", err)
		}
	default:
		plain, err = decryptLegacy(blob, legacyKey(legacyPassword(m, password), s.legacySecret))
		if err != nil {
			return Retrieved{}, err
		}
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

// authorize applies the password rules to m. It returns the input key
// material for v2 envelopes (the argon2id output, or the server secret for a
// send without a password) and whether m is a legacy plaintext-password row,
// which cannot hold a v2 envelope. Wrong or missing passwords are ErrForbidden.
func (s *Service) authorize(ctx context.Context, m models.Send, password string) (ikm []byte, legacyPlaintext bool, err error) {
	switch {
	case m.Password == "":
		return s.secretKey, false, nil

	case security.IsPasswordHash(m.Password):
		if password == "" {
			return nil, false, ErrForbidden
		}
		ikm, ok, err := security.VerifyPassword(ctx, password, m.Password)
		if err != nil {
			return nil, false, fmt.Errorf("verify password: %w", err)
		}
		if !ok {
			return nil, false, ErrForbidden
		}
		return ikm, false, nil

	default:
		if password == "" || !legacyPasswordMatches(m.Password, password) {
			return nil, false, ErrForbidden
		}
		return nil, true, nil
	}
}

// legacyPassword returns the password that forms the legacy AES key of m. A
// send without a password was encrypted with the server secret, so a supplied
// password is ignored for it.
func legacyPassword(m models.Send, supplied string) string {
	if m.Password == "" {
		return ""
	}
	return supplied
}
