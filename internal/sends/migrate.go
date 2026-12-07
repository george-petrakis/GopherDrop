package sends

import (
	"context"
	"fmt"

	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/models"
	"github.com/kek-Sec/gopherdrop/internal/security"
)

// MigrateLegacyPasswords replaces every plaintext send password with an
// argon2id hash in place and returns how many rows it updated. It is
// idempotent: rows that already hold a hash are skipped. Each update only
// applies if the password is still the plaintext that was read, so a
// concurrent change is never overwritten. Ciphertexts are not touched: legacy
// content stays AES-CFB until it is read or expires, because re-encrypting a
// password-protected send would need its password.
//
// It logs nothing and its errors never contain passwords or hashes.
func MigrateLegacyPasswords(ctx context.Context, db *gorm.DB) (int, error) {
	var rows []models.Send
	err := db.Select("hash, password").
		Where("password <> '' AND password NOT LIKE ?", security.PasswordHashPrefix+"%").
		Find(&rows).Error
	if err != nil {
		return 0, fmt.Errorf("list legacy passwords: %w", err)
	}

	migrated := 0
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return migrated, err
		}
		encoded, _, err := security.HashPassword(ctx, row.Password)
		if err != nil {
			return migrated, fmt.Errorf("hash legacy password: %w", err)
		}
		res := db.Model(&models.Send{}).
			Where("hash = ? AND password = ?", row.Hash, row.Password).
			UpdateColumn("password", encoded)
		if res.Error != nil {
			return migrated, fmt.Errorf("update legacy password: %w", res.Error)
		}
		migrated += int(res.RowsAffected)
	}
	return migrated, nil
}
