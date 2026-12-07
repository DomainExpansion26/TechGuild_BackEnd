package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// MilestoneExportPackage statuses. A package is minted by the solo freelancer's
// export-package endpoint ("ready_to_upload"), consumed by submit-work ("used"),
// or auto-retired once its 14-day window lapses ("expired").
const (
	ExportPackageStatusReadyToUpload = "ready_to_upload"
	ExportPackageStatusUsed          = "used"
	ExportPackageStatusExpired       = "expired"
)

// MilestoneExportPackage is a verified deliverable bundle the solo freelancer
// staged for upload from the Deliverable Verification & Export Library. It is
// scoped to one milestone and owned by its freelancer; FreelancerID plus the
// (quest, milestone) pair keep listing and ownership checks single-scan.
type MilestoneExportPackage struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	QuestID      uuid.UUID `gorm:"type:uuid;not null;index" json:"questId"`
	MilestoneID  uuid.UUID `gorm:"type:uuid;not null;index" json:"milestoneId"`
	FreelancerID uuid.UUID `gorm:"type:uuid;not null;index" json:"freelancerId"`

	FileName string `gorm:"type:varchar(255);not null" json:"fileName"`
	// StorageURL is the verified asset URL (the temp upload promoted to a package).
	StorageURL string `gorm:"type:text;not null" json:"storageUrl"`

	VerificationPercent int            `gorm:"not null;default:0" json:"verificationPercent"`
	CompletedCriteria   datatypes.JSON `gorm:"type:jsonb" json:"completedCriteria,omitempty"`
	PendingCriteria     datatypes.JSON `gorm:"type:jsonb" json:"pendingCriteria,omitempty"`

	Status    string    `gorm:"type:varchar(32);not null;default:'ready_to_upload';index" json:"status"`
	ExpiresAt time.Time `gorm:"not null;index" json:"expiresAt"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (p *MilestoneExportPackage) BeforeCreate(tx *gorm.DB) error {
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	return nil
}
