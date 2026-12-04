package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// BeforeCreate fills the primary key the same way every other model in this
// package does, so sessions can be created against any SQL backend (the
// gen_random_uuid() DDL default only exists on Postgres).
func (s *UserSession) BeforeCreate(tx *gorm.DB) error {
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	return nil
}

type UserSession struct {
	ID           uuid.UUID `gorm:"type:uuid;primaryKey"`
	UserID       uuid.UUID `gorm:"type:uuid;not null"`
	RefreshToken string    `gorm:"type:text;not null"`
	Device       string    `gorm:"size:255"`
	IPAddress    string    `gorm:"size:100"`
	UserAgent    string    `gorm:"size:255"`
	IsRevoked    bool      `gorm:"default:false"`
	ExpiresAt    time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    gorm.DeletedAt `gorm:"index"`
}
