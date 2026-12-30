package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type HelpTicketStatus string

const (
	HelpTicketStatusPending  HelpTicketStatus = "Pending"
	HelpTicketStatusResolved HelpTicketStatus = "Resolved"
	HelpTicketStatusClosed   HelpTicketStatus = "Closed"
)

type HelpTicket struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	SerialNo int64 `gorm:"autoIncrement;uniqueIndex;not null" json:"sr_no"`

	UserID uuid.UUID `gorm:"type:uuid;not null;index" json:"user_id"`
	User   User      `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`

	Subject     string           `gorm:"type:varchar(255);not null" json:"subject"`
	Description string           `gorm:"type:text;not null" json:"description"`
	Status      HelpTicketStatus `gorm:"type:varchar(20);not null;default:'Pending';index" json:"status"`

	Attachments []HelpTicketAttachment `gorm:"foreignKey:TicketID;constraint:OnDelete:CASCADE" json:"attachments,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (t *HelpTicket) BeforeCreate(tx *gorm.DB) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	return nil
}

type HelpTicketAttachment struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	TicketID uuid.UUID  `gorm:"type:uuid;not null;index" json:"ticket_id"`
	Ticket   HelpTicket `gorm:"foreignKey:TicketID;constraint:OnDelete:CASCADE" json:"-"`

	FileName      string `gorm:"type:varchar(255);not null" json:"file_name"`
	FileURL       string `gorm:"type:text;not null" json:"file_url"`
	PublicID      string `gorm:"type:varchar(500);not null" json:"-"`
	ResourceType  string `gorm:"type:varchar(20);not null" json:"-"`
	FileType      string `gorm:"type:varchar(20);not null" json:"file_type"`
	FileSizeBytes int64  `gorm:"not null" json:"file_size_bytes"`

	CreatedAt time.Time `json:"created_at"`
}

func (a *HelpTicketAttachment) BeforeCreate(tx *gorm.DB) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	return nil
}

type HelpFeedback struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	UserID uuid.UUID `gorm:"type:uuid;not null;index" json:"user_id"`
	User   User      `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`

	Stars    float64 `gorm:"type:numeric(3,1);not null" json:"stars"`
	Feedback string  `gorm:"type:text;not null" json:"feedback"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (f *HelpFeedback) BeforeCreate(tx *gorm.DB) error {
	if f.ID == uuid.Nil {
		f.ID = uuid.New()
	}
	return nil
}
