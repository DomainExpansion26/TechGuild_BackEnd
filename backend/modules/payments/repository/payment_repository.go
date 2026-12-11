package repository

import (
	"errors"
	"time"

	"techguild-backend/database/postgres"
	"techguild-backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PaymentRepository interface {
	Create(payment *models.Payment) error
	GetByID(id uuid.UUID) (*models.Payment, error)
	GetByIDForUpdate(id uuid.UUID) (*models.Payment, error)
	GetByProviderPaymentID(provider, providerPaymentID string) (*models.Payment, error)
	// GetByIdempotencyKey is user-scoped (SEC-003): a client may only resolve
	// their own idempotency key. Another user's key is indistinguishable from
	// "not found" here; a colliding insert is rejected by uniq_payment_idem
	// and mapped to a safe conflict error by the service.
	GetByIdempotencyKey(key string, userID uuid.UUID) (*models.Payment, error)
	UpdateStatus(id uuid.UUID, status models.PaymentStatus) error
	MarkCaptured(id uuid.UUID, providerPaymentID string) error
	MarkFailed(id uuid.UUID, reason string) error
	ListByUser(userID uuid.UUID) ([]models.Payment, error)
	ListByQuestMilestone(questMilestoneID uuid.UUID) ([]models.Payment, error)

	WithTransaction(fn func(txRepo PaymentRepository) error) error
	GetByProviderOrderID(provider, orderID string) (*models.Payment, error)
	ListPendingOlderThan(minutes int, limit int) ([]models.Payment, error)
}

// Pending-payment batch bounds (PAY-101): reconciliation must never load an
// unbounded set of stale rows in one query.
const (
	defaultPendingPaymentBatch = 200
	maxPendingPaymentBatch     = 1000
)

type paymentRepository struct {
	db *gorm.DB
}

func NewPaymentRepository() PaymentRepository {
	return &paymentRepository{db: postgres.DB}
}

func NewPaymentRepositoryTx(tx *gorm.DB) PaymentRepository {
	return &paymentRepository{db: tx}
}

func (r *paymentRepository) WithTransaction(fn func(txRepo PaymentRepository) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return fn(NewPaymentRepositoryTx(tx))
	})
}

func (r *paymentRepository) Create(payment *models.Payment) error {
	return r.db.Create(payment).Error
}

func (r *paymentRepository) GetByID(id uuid.UUID) (*models.Payment, error) {
	var p models.Payment
	err := r.db.Where("id = ?", id).First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *paymentRepository) GetByProviderPaymentID(provider, providerPaymentID string) (*models.Payment, error) {
	var p models.Payment
	err := r.db.
		Where("provider = ? AND provider_payment_id = ?", provider, providerPaymentID).
		First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// GetByIDForUpdate — row-level lock (SELECT ... FOR UPDATE) inside an existing
// transaction. Callers re-read the payment here because their status guards ran
// outside the tx, where a concurrent webhook could slip in between.
func (r *paymentRepository) GetByIDForUpdate(id uuid.UUID) (*models.Payment, error) {
	var p models.Payment
	err := r.db.
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", id).
		First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *paymentRepository) GetByIdempotencyKey(key string, userID uuid.UUID) (*models.Payment, error) {
	var p models.Payment
	err := r.db.Where("idempotency_key = ? AND user_id = ?", key, userID).First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *paymentRepository) UpdateStatus(id uuid.UUID, status models.PaymentStatus) error {
	res := r.db.
		Model(&models.Payment{}).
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

func (r *paymentRepository) MarkCaptured(id uuid.UUID, providerPaymentID string) error {
	res := r.db.
		Model(&models.Payment{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":              models.PaymentStatusCaptured,
			"provider_payment_id": providerPaymentID,
			"captured_at":         gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *paymentRepository) MarkFailed(id uuid.UUID, reason string) error {
	res := r.db.
		Model(&models.Payment{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":         models.PaymentStatusFailed,
			"failed_at":      gorm.Expr("NOW()"),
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

func (r *paymentRepository) ListByUser(userID uuid.UUID) ([]models.Payment, error) {
	var payments []models.Payment
	err := r.db.
		Where("user_id = ?", userID).
		Order("created_at DESC").
		Find(&payments).Error
	return payments, err
}

func (r *paymentRepository) ListByQuestMilestone(questMilestoneID uuid.UUID) ([]models.Payment, error) {
	var payments []models.Payment
	err := r.db.
		Where("quest_milestone_id = ?", questMilestoneID).
		Order("created_at DESC").
		Find(&payments).Error
	return payments, err
}

var _ = errors.Is

func (r *paymentRepository) GetByProviderOrderID(provider, orderID string) (*models.Payment, error) {
	var p models.Payment
	err := r.db.
		Where("provider = ? AND provider_order_id = ?", provider, orderID).
		First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *paymentRepository) ListPendingOlderThan(minutes int, limit int) ([]models.Payment, error) {
	var payments []models.Payment
	cutoff := time.Now().Add(-time.Duration(minutes) * time.Minute)

	// PAY-101: bound each reconciliation pass. A non-positive limit falls back
	// to the default; the cap stops a caller asking for the whole table.
	if limit <= 0 {
		limit = defaultPendingPaymentBatch
	}
	if limit > maxPendingPaymentBatch {
		limit = maxPendingPaymentBatch
	}

	// 'pending' ya 'failed' status wale payments jo purane ho chuke hain.
	// Deterministic order (oldest first, id as tiebreaker) so successive passes
	// process every row exactly once as earlier ones leave the pending set.
	err := r.db.
		Where("status IN ('pending', 'failed') AND created_at < ?", cutoff).
		Order("created_at ASC, id ASC").
		Limit(limit).
		Find(&payments).Error
	return payments, err
}
