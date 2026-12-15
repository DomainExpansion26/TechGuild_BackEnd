package repository

import (
	"techguild-backend/database/postgres"
	"techguild-backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type EscrowTransactionRepository interface {
	Create(escrow *models.EscrowTransaction) error
	GetByID(id uuid.UUID) (*models.EscrowTransaction, error)
	GetByQuestMilestoneID(questMilestoneID uuid.UUID) (*models.EscrowTransaction, error)
	GetByReleaseIdempotencyKey(questMilestoneID uuid.UUID, key string) (*models.EscrowTransaction, error)
	UpdateStatus(id uuid.UUID, status models.EscrowStatus) error
	MarkHeld(id uuid.UUID, providerEscrowID string) error
	MarkReleased(id uuid.UUID) error
	MarkRefunded(id uuid.UUID) error
	MarkFailed(id uuid.UUID, reason string) error
	GetByQuestMilestoneIDForUpdate(questMilestoneID uuid.UUID) (*models.EscrowTransaction, error)
	Save(escrow *models.EscrowTransaction) error

	WithTransaction(fn func(txRepo EscrowTransactionRepository) error) error
}

type escrowTransactionRepository struct {
	db *gorm.DB
}

func NewEscrowTransactionRepository() EscrowTransactionRepository {
	return &escrowTransactionRepository{db: postgres.DB}
}

func NewEscrowTransactionRepositoryTx(tx *gorm.DB) EscrowTransactionRepository {
	return &escrowTransactionRepository{db: tx}
}

func (r *escrowTransactionRepository) WithTransaction(fn func(txRepo EscrowTransactionRepository) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return fn(NewEscrowTransactionRepositoryTx(tx))
	})
}

func (r *escrowTransactionRepository) Create(escrow *models.EscrowTransaction) error {
	return r.db.Create(escrow).Error
}

func (r *escrowTransactionRepository) GetByID(id uuid.UUID) (*models.EscrowTransaction, error) {
	var e models.EscrowTransaction
	err := r.db.Where("id = ?", id).First(&e).Error
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// GetByQuestMilestoneID returns the milestone's one non-failed escrow row.
// A milestone can hold several attempts once one has failed, so filtering here
// keeps release/refund from picking the dead row. `refunded` rows stay visible
// because the refund replay paths read them back.
func (r *escrowTransactionRepository) GetByQuestMilestoneID(questMilestoneID uuid.UUID) (*models.EscrowTransaction, error) {
	var e models.EscrowTransaction
	err := r.db.
		Where("quest_milestone_id = ? AND status <> ?", questMilestoneID, models.EscrowStatusFailed).
		First(&e).Error
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *escrowTransactionRepository) GetByReleaseIdempotencyKey(questMilestoneID uuid.UUID, key string) (*models.EscrowTransaction, error) {
	var e models.EscrowTransaction
	err := r.db.
		Where("quest_milestone_id = ? AND release_idempotency_key = ?", questMilestoneID, key).
		First(&e).Error
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *escrowTransactionRepository) GetByQuestMilestoneIDForUpdate(questMilestoneID uuid.UUID) (*models.EscrowTransaction, error) {
	var e models.EscrowTransaction
	err := r.db.
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("quest_milestone_id = ? AND status <> ?", questMilestoneID, models.EscrowStatusFailed).
		First(&e).Error
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *escrowTransactionRepository) Save(escrow *models.EscrowTransaction) error {
	return r.db.Save(escrow).Error
}

func (r *escrowTransactionRepository) UpdateStatus(id uuid.UUID, status models.EscrowStatus) error {
	res := r.db.
		Model(&models.EscrowTransaction{}).
		Where("id = ?", id).
		Update("status", status)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *escrowTransactionRepository) MarkHeld(id uuid.UUID, providerEscrowID string) error {
	res := r.db.
		Model(&models.EscrowTransaction{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":             models.EscrowStatusHeld,
			"provider_escrow_id": providerEscrowID,
			"held_at":            gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *escrowTransactionRepository) MarkReleased(id uuid.UUID) error {
	res := r.db.
		Model(&models.EscrowTransaction{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":      models.EscrowStatusReleased,
			"released_at": gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *escrowTransactionRepository) MarkRefunded(id uuid.UUID) error {
	res := r.db.
		Model(&models.EscrowTransaction{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":      models.EscrowStatusRefunded,
			"refunded_at": gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *escrowTransactionRepository) MarkFailed(id uuid.UUID, reason string) error {
	res := r.db.
		Model(&models.EscrowTransaction{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":         models.EscrowStatusFailed,
			"failure_reason": reason,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
