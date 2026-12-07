package utils

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

func IsDuplicateKeyError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" // Unique violation error code
	}
	return false
}

// IsIdempotencyConflict reports whether err is a unique-index violation on an
// idempotency-key insert (SEC-003). Covers both Postgres (pgx 23505, used in
// production) and GORM-translated duplicate-key errors (used by sqlite tests).
func IsIdempotencyConflict(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey) || IsDuplicateKeyError(err)
}

// GetDuplicateKeyConstraint returns the constraint name that caused a
// unique-violation error, or "" if err is not a duplicate-key error.
func GetDuplicateKeyConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName
	}
	return ""
}
