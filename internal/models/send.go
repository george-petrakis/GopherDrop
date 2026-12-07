package models

import "time"

// Crypto formats of a send. Rows written before the column existed read as NULL, which scans as
// CryptoFormatLegacy.
const (
	// CryptoFormatLegacy: pre-1.3.0 AES-CFB data, plaintext (or empty) password.
	CryptoFormatLegacy = 0
	// CryptoFormatLegacyHashed: pre-1.3.0 AES-CFB data whose password was hashed in place by the
	// 1.3.0 startup migration.
	CryptoFormatLegacyHashed = 1
	// CryptoFormatV2: AES-256-GCM "v2:" envelope; password empty or an argon2id verifier.
	CryptoFormatV2 = 2
)

// Send represents a stored secret send, either text or file.
type Send struct {
	Hash      string `gorm:"primary_key"` // Random hash as the unique identifier
	Type      string
	Data      string
	FilePath  string
	FileName  string
	Password  string
	OneTime   bool
	ExpiresAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
	// CryptoFormat selects the cipher of the stored blob (one of the CryptoFormat constants). It is
	// deliberately not derived from the blob itself. There is no default tag, so a zero value is
	// written explicitly; NULL (rows from before the column existed) scans as zero.
	CryptoFormat int `gorm:"column:crypto_format"`
}
