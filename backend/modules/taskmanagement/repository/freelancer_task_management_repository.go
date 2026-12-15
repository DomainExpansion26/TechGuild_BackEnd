package repository

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// ActivityRow is a joined activity-feed row. The quest title is denormalized so
// the cross-quest solo feed stays a single scan.
type ActivityRow struct {
	ID         uuid.UUID
	QuestID    uuid.UUID
	QuestTitle string
	ActionType string
	Title      string
	CreatedAt  time.Time
}

// FreelancerTaskManagementRepository is persistence for the Solo Freelancer
// Task Management Dashboard (/v1/freelancer/task-management/*). Every quest and
// milestone read enforces party_id IS NULL AND assigned_freelancer_id = caller so
// team quests can never leak into the solo surface.
type FreelancerTaskManagementRepository interface {
	ListSoloQuestsByStatus(freelancerID uuid.UUID, statuses []string) ([]models.Quest, error)

	ListSoloQuestsByStatusPaginated(freelancerID uuid.UUID, statuses []string, sortBy string, limit, offset int) ([]models.Quest, int64, error)

	GetSoloQuest(freelancerID, questID uuid.UUID) (*models.Quest, error)
	GetSoloMilestone(freelancerID, milestoneID uuid.UUID) (*models.QuestMilestone, *models.Quest, error)
	ClientVerified(userID uuid.UUID) (bool, error)
	SumWalletCreditsSince(freelancerID uuid.UUID, since time.Time) (int64, error)
	ListActivities(freelancerID uuid.UUID, since time.Time, limit int) ([]ActivityRow, error)
	ListActivitiesByQuest(questID uuid.UUID, limit int) ([]ActivityRow, error)

	CreateExportPackage(p *models.MilestoneExportPackage) error
	GetExportPackage(id uuid.UUID) (*models.MilestoneExportPackage, error)
	ListExportPackages(freelancerID uuid.UUID, status string) ([]models.MilestoneExportPackage, error)

	ListExportPackagesPaginated(freelancerID uuid.UUID, status string, limit, offset int) ([]models.MilestoneExportPackage, int64, error)

	ExpireOverduePackages(freelancerID uuid.UUID, now time.Time) error
	UpdatePackageStatus(id uuid.UUID, status string) error

	CreateAttachment(a *models.MilestoneAttachment) error
	UpdateMilestoneStatus(milestoneID uuid.UUID, from, to models.MilestoneStatus) error
	CreateActivity(a *models.QuestActivity) error

	WithTransaction(fn func(txRepo FreelancerTaskManagementRepository) error) error
}

type freelancerTaskManagementRepository struct {
	db *gorm.DB
}

func NewFreelancerTaskManagementRepository() FreelancerTaskManagementRepository {
	return &freelancerTaskManagementRepository{db: postgres.DB}
}

func NewFreelancerTaskManagementRepositoryWithDB(db *gorm.DB) FreelancerTaskManagementRepository {
	return &freelancerTaskManagementRepository{db: db}
}

func (r *freelancerTaskManagementRepository) WithTransaction(fn func(txRepo FreelancerTaskManagementRepository) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return fn(&freelancerTaskManagementRepository{db: tx})
	})
}

// ============================================================
// Quests & milestones (solo-isolated)
// ============================================================

// ListSoloQuestsByStatus returns the caller's solo quests whose status is in the
// given set, newest first (created_at DESC). An empty status set means "all".
func (r *freelancerTaskManagementRepository) ListSoloQuestsByStatus(freelancerID uuid.UUID, statuses []string) ([]models.Quest, error) {
	var quests []models.Quest
	q := r.db.
		Preload("Client").
		Preload("Milestones", func(db *gorm.DB) *gorm.DB { return db.Order("order_index ASC") }).
		Preload("Milestones.Tasks").
		Where("assigned_freelancer_id = ? AND party_id IS NULL", freelancerID)
	if len(statuses) > 0 {
		q = q.Where("status IN ?", statuses)
	}
	err := q.Order("created_at DESC").Find(&quests).Error
	return quests, err
}

func (r *freelancerTaskManagementRepository) ListSoloQuestsByStatusPaginated(freelancerID uuid.UUID, statuses []string, sortBy string, limit, offset int) ([]models.Quest, int64, error) {
	baseQuery := r.db.Model(&models.Quest{}).
		Where("assigned_freelancer_id = ? AND party_id IS NULL", freelancerID)

	if len(statuses) > 0 {
		baseQuery = baseQuery.Where("status IN ?", statuses)
	}

	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	q := r.db.
		Preload("Client").
		Preload("Milestones", func(db *gorm.DB) *gorm.DB {
			return db.Order("order_index ASC")
		}).
		Preload("Milestones.Tasks").
		Where("assigned_freelancer_id = ? AND party_id IS NULL", freelancerID)

	if len(statuses) > 0 {
		q = q.Where("status IN ?", statuses)
	}

	switch sortBy {
	case "due_soon":
		q = q.Order(
			"COALESCE(published_at, created_at) + (timeline_days * INTERVAL '1 day') ASC",
		).Order("id ASC")

	case "priority":
		q = q.Order(`
            CASE quest_type
                WHEN 'emergency' THEN 0
                WHEN 'long_term' THEN 2
                ELSE 1
            END ASC
        `).Order("created_at DESC").Order("id DESC")

	default:
		q = q.Order("created_at DESC").Order("id DESC")
	}

	var quests []models.Quest

	err := q.Limit(limit).Offset(offset).Find(&quests).Error
	if err != nil {
		return nil, 0, err
	}

	return quests, total, nil
}

func (r *freelancerTaskManagementRepository) GetSoloQuest(freelancerID, questID uuid.UUID) (*models.Quest, error) {
	var quest models.Quest
	err := r.db.
		Preload("Client").
		Preload("Milestones", func(db *gorm.DB) *gorm.DB { return db.Order("order_index ASC") }).
		Preload("Milestones.Tasks").
		Where("id = ? AND assigned_freelancer_id = ? AND party_id IS NULL", questID, freelancerID).
		First(&quest).Error
	if err != nil {
		return nil, err
	}
	return &quest, nil
}

func (r *freelancerTaskManagementRepository) GetSoloMilestone(freelancerID, milestoneID uuid.UUID) (*models.QuestMilestone, *models.Quest, error) {
	var m models.QuestMilestone
	err := r.db.Model(&models.QuestMilestone{}).
		Select("quest_milestones.*").
		Joins("JOIN quests ON quests.id = quest_milestones.quest_id").
		Where("quest_milestones.id = ? AND quests.assigned_freelancer_id = ? AND quests.party_id IS NULL",
			milestoneID, freelancerID).
		Preload("Tasks").
		First(&m).Error
	if err != nil {
		return nil, nil, err
	}

	var quest models.Quest
	if err := r.db.Where("id = ?", m.QuestID).First(&quest).Error; err != nil {
		return nil, nil, err
	}
	return &m, &quest, nil
}

func (r *freelancerTaskManagementRepository) ClientVerified(userID uuid.UUID) (bool, error) {
	var count int64
	err := r.db.Table("verification_records").
		Where("user_id = ? AND status = ?", userID, models.VerificationApproved).
		Count(&count).Error
	return count > 0, err
}

// SumWalletCreditsSince returns the caller's released-funds credits (paise) in
// the window, as COALESCE(SUM(amount_minor), 0).
func (r *freelancerTaskManagementRepository) SumWalletCreditsSince(freelancerID uuid.UUID, since time.Time) (int64, error) {
	var sum int64
	row := r.db.Model(&models.WalletTransaction{}).
		Select("COALESCE(SUM(amount_minor), 0)").
		Where("user_id = ? AND type = ? AND created_at >= ?", freelancerID, models.WalletTxTypeCredit, since).
		Row()
	if err := row.Scan(&sum); err != nil {
		return 0, err
	}
	return sum, nil
}

func (r *freelancerTaskManagementRepository) ListActivities(freelancerID uuid.UUID, since time.Time, limit int) ([]ActivityRow, error) {
	var rows []ActivityRow
	err := r.db.Table("quest_activities").
		Select("quest_activities.id, quest_activities.quest_id, quests.title AS quest_title, quest_activities.action_type, quest_activities.title, quest_activities.created_at").
		Joins("JOIN quests ON quests.id = quest_activities.quest_id").
		Where("quests.assigned_freelancer_id = ? AND quests.party_id IS NULL", freelancerID).
		Where("quest_activities.created_at >= ?", since).
		Order("quest_activities.created_at DESC").
		Limit(limit).
		Scan(&rows).Error
	return rows, err
}

func (r *freelancerTaskManagementRepository) ListActivitiesByQuest(questID uuid.UUID, limit int) ([]ActivityRow, error) {
	var rows []ActivityRow
	err := r.db.Table("quest_activities").
		Select("quest_activities.id, quest_activities.quest_id, quests.title AS quest_title, quest_activities.action_type, quest_activities.title, quest_activities.created_at").
		Joins("JOIN quests ON quests.id = quest_activities.quest_id").
		Where("quest_activities.quest_id = ?", questID).
		Order("quest_activities.created_at DESC").
		Limit(limit).
		Scan(&rows).Error
	return rows, err
}

// ============================================================
// Export packages
// ============================================================

func (r *freelancerTaskManagementRepository) CreateExportPackage(p *models.MilestoneExportPackage) error {
	return r.db.Create(p).Error
}

func (r *freelancerTaskManagementRepository) GetExportPackage(id uuid.UUID) (*models.MilestoneExportPackage, error) {
	var p models.MilestoneExportPackage
	if err := r.db.Where("id = ?", id).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *freelancerTaskManagementRepository) ListExportPackages(freelancerID uuid.UUID, status string) ([]models.MilestoneExportPackage, error) {
	q := r.db.Where("freelancer_id = ?", freelancerID)
	if status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}
	var out []models.MilestoneExportPackage
	err := q.Order("created_at DESC").Find(&out).Error
	return out, err
}

func (r *freelancerTaskManagementRepository) ListExportPackagesPaginated(freelancerID uuid.UUID, status string, limit, offset int) ([]models.MilestoneExportPackage, int64, error) {
	baseQuery := r.db.Model(&models.MilestoneExportPackage{}).
		Where("freelancer_id = ?", freelancerID)

	if status != "" && status != "all" {
		baseQuery = baseQuery.Where("status = ?", status)
	}

	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	q := r.db.Where("freelancer_id = ?", freelancerID)

	if status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}

	var packages []models.MilestoneExportPackage

	err := q.
		Order("created_at DESC").
		Order("id DESC").
		Limit(limit).
		Offset(offset).
		Find(&packages).Error

	if err != nil {
		return nil, 0, err
	}

	return packages, total, nil
}

func (r *freelancerTaskManagementRepository) ExpireOverduePackages(freelancerID uuid.UUID, now time.Time) error {
	return r.db.Model(&models.MilestoneExportPackage{}).
		Where("freelancer_id = ? AND status = ? AND expires_at < ?",
			freelancerID, models.ExportPackageStatusReadyToUpload, now).
		Update("status", models.ExportPackageStatusExpired).Error
}

func (r *freelancerTaskManagementRepository) UpdatePackageStatus(id uuid.UUID, status string) error {
	return r.db.Model(&models.MilestoneExportPackage{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{"status": status, "updated_at": time.Now()}).Error
}

// ============================================================
// Deliverables & activity
// ============================================================

func (r *freelancerTaskManagementRepository) CreateAttachment(a *models.MilestoneAttachment) error {
	return r.db.Create(a).Error
}

// UpdateMilestoneStatus is a compare-and-set: it only advances the milestone when
// the row is still in the expected `from` state, so a stale
// submission cannot clobber a milestone the client has already released.
func (r *freelancerTaskManagementRepository) UpdateMilestoneStatus(milestoneID uuid.UUID, from, to models.MilestoneStatus) error {
	res := r.db.Model(&models.QuestMilestone{}).
		Where("id = ? AND status = ?", milestoneID, from).
		Updates(map[string]interface{}{"status": to, "updated_at": time.Now()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *freelancerTaskManagementRepository) CreateActivity(a *models.QuestActivity) error {
	return r.db.Create(a).Error
}
