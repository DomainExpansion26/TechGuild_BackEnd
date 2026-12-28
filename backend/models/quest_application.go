package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

type ApplicationStatus string

const (
	ApplicationPending     ApplicationStatus = "pending"
	ApplicationUnderReview ApplicationStatus = "under_review"
	ApplicationShortlisted ApplicationStatus = "shortlisted"
	ApplicationAccepted    ApplicationStatus = "accepted"
	ApplicationRejected    ApplicationStatus = "rejected"
	ApplicationWithdrawn   ApplicationStatus = "withdrawn"
)

type PaymentType string

const (
	PaymentTypeMilestoneWise         PaymentType = "milestone_wise"
	PaymentTypeAdvancePlusCompletion PaymentType = "advance_plus_completion"
)

type ApplicationAvailability string

const (
	ApplicationAvailabilityAvailableNow ApplicationAvailability = "available_now"
	ApplicationAvailabilityWithin7Days  ApplicationAvailability = "within_7_days"
	ApplicationAvailabilityWithin14Days ApplicationAvailability = "within_14_days"
)

// QuestApplication represents a bid/application by a freelancer OR an agency (party).
type QuestApplication struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey"`

	// Unique: one application per user per quest
	QuestID      uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_quest_freelancer" json:"quest_id"`
	FreelancerID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_quest_freelancer" json:"freelancer_id"`

	// Optional: set if applying as agency. Nil = individual freelancer.
	PartyID *uuid.UUID `gorm:"type:uuid;index" json:"party_id,omitempty"`

	// Relations
	Quest      Quest  `gorm:"foreignKey:QuestID;constraint:OnDelete:CASCADE" json:"-"`
	Freelancer User   `gorm:"foreignKey:FreelancerID;constraint:OnDelete:CASCADE" json:"-"`
	Party      *Party `gorm:"foreignKey:PartyID" json:"-"`

	// Bid details
	CoverLetter        string                  `gorm:"type:text;not null" json:"cover_letter"`
	ProposedBudget     int64                   `gorm:"not null" json:"proposed_budget"` // paise
	Currency           string                  `gorm:"type:varchar(10);default:'INR'" json:"currency"`
	EstimatedDuration  string                  `gorm:"type:varchar(100)" json:"estimated_duration"`
	Availability       ApplicationAvailability `gorm:"type:varchar(30);default:'available_now'" json:"availability"`
	HighlightedSkills  pq.StringArray          `gorm:"type:text[]" json:"highlighted_skills"`
	PaymentType        PaymentType             `gorm:"type:varchar(40);default:'milestone_wise'" json:"payment_type"`
	AdvancePercentage  int                     `gorm:"default:0" json:"advance_percentage"`
	CommitmentAccepted bool                    `gorm:"default:false" json:"commitment_accepted"`

	Status ApplicationStatus `gorm:"type:varchar(30);default:'pending';index" json:"status"`

	SubmittedAt   *time.Time `json:"submitted_at,omitempty"`
	ViewedAt      *time.Time `json:"viewed_at,omitempty"`
	ShortlistedAt *time.Time `json:"shortlisted_at,omitempty"`
	AcceptedAt    *time.Time `json:"accepted_at,omitempty"`
	RejectedAt    *time.Time `json:"rejected_at,omitempty"`
	WithdrawnAt   *time.Time `json:"withdrawn_at,omitempty"`
	RejectReason  string     `gorm:"type:text" json:"reject_reason,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (a *QuestApplication) BeforeCreate(tx *gorm.DB) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	if a.SubmittedAt == nil {
		now := time.Now()
		a.SubmittedAt = &now
	}
	return nil
}
