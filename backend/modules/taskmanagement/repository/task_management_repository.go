package repository

import (
	"techguild-backend/apperrors"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// apperrors.ErrQuestNotFullySettled means at least one milestone is unreleased or its money
// has not actually moved. The service layer maps it onto its own public sentinel.

type TaskManagementRepository interface {
	GetClientActiveQuests(clientID uuid.UUID, statuses []string) ([]models.Quest, error)
	GetQuestByIDAndClient(questID, clientID uuid.UUID) (*models.Quest, error)
	GetMilestoneByID(milestoneID uuid.UUID) (*models.QuestMilestone, error)
	GetMilestoneWithQuest(milestoneID uuid.UUID) (*models.QuestMilestone, *models.Quest, error)
	CreateMilestone(quest *models.Quest, milestone *models.QuestMilestone) error
	DeleteMilestone(milestoneID uuid.UUID, questID uuid.UUID) error
	UpdateMilestoneStatus(milestoneID uuid.UUID, status models.MilestoneStatus, approvedAt *time.Time) error
	LogMilestoneApproval(log *models.MilestoneApprovalLog) error
	UpdateQuestStatus(questID uuid.UUID, status models.QuestStatus) error
	UpsertQuestReview(review *models.QuestReview) error
	CreateActivity(activity *models.QuestActivity) error
	GetActivitiesByQuestID(questID uuid.UUID, since *time.Time, limit, offset int) ([]models.QuestActivity, int64, error)
	GetRecentActivities(questID uuid.UUID, limit int) ([]models.QuestActivity, error)
	GetMetrics(clientID uuid.UUID, questID *uuid.UUID) (taskmanagementdto.TaskManagementMetricsResponse, error)
	CreateTask(task *models.Task) error
	GetTaskByID(taskID uuid.UUID) (*models.Task, error)
	GetTaskByIDWithQuest(taskID uuid.UUID) (*models.Task, error)
	GetTasksByQuest(questID uuid.UUID) ([]models.Task, error)
	UpdateTaskStatus(taskID uuid.UUID, status models.TaskStatus) error
	GetQuestByID(questID uuid.UUID) (*models.Quest, error)
	VerifyQuestFullySettled(questID uuid.UUID) error
	CountAttachmentsByMilestone(questID uuid.UUID) (map[uuid.UUID]int64, error)
	ClientVerified(userID uuid.UUID) (bool, error)
}

type taskManagementRepository struct {
	db *gorm.DB
}

func NewTaskManagementRepository() TaskManagementRepository {
	return &taskManagementRepository{db: postgres.DB}
}

func NewTaskManagementRepositoryWithDB(db *gorm.DB) TaskManagementRepository {
	return &taskManagementRepository{db: db}
}

// GetClientActiveQuests returns the caller's quests in the given status set,
// newest first (created_at DESC). An empty status set means "all".
func (r *taskManagementRepository) GetClientActiveQuests(clientID uuid.UUID, statuses []string) ([]models.Quest, error) {
	var quests []models.Quest
	q := r.db.
		Preload("Milestones", func(db *gorm.DB) *gorm.DB { return db.Order("order_index ASC") }).
		Preload("Milestones.Tasks").
		Preload("AssignedFreelancer").
		Preload("AcceptedParty").
		Where("client_id = ?", clientID)
	if len(statuses) > 0 {
		q = q.Where("status IN ?", statuses)
	}
	err := q.Order("created_at DESC").Find(&quests).Error
	return quests, err
}

func (r *taskManagementRepository) GetQuestByIDAndClient(questID, clientID uuid.UUID) (*models.Quest, error) {
	var quest models.Quest
	err := r.db.
		Preload("Milestones", func(db *gorm.DB) *gorm.DB {
			return db.Order("order_index ASC")
		}).
		Preload("Milestones.Tasks.Assignee").
		Preload("AssignedFreelancer").
		Where("id = ? AND client_id = ?", questID, clientID).
		First(&quest).Error

	if err != nil {
		return nil, err
	}
	return &quest, nil
}

func (r *taskManagementRepository) GetMilestoneByID(milestoneID uuid.UUID) (*models.QuestMilestone, error) {
	var milestone models.QuestMilestone
	err := r.db.
		Preload("Tasks", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at ASC")
		}).
		Preload("Tasks.Assignee").
		Where("id = ?", milestoneID).
		First(&milestone).Error

	if err != nil {
		return nil, err
	}
	return &milestone, nil
}

func (r *taskManagementRepository) GetMilestoneWithQuest(milestoneID uuid.UUID) (*models.QuestMilestone, *models.Quest, error) {
	var milestone models.QuestMilestone
	if err := r.db.Where("id = ?", milestoneID).First(&milestone).Error; err != nil {
		return nil, nil, err
	}

	var quest models.Quest
	if err := r.db.Where("id = ?", milestone.QuestID).First(&quest).Error; err != nil {
		return &milestone, nil, err
	}

	return &milestone, &quest, nil
}

func (r *taskManagementRepository) CreateMilestone(quest *models.Quest, milestone *models.QuestMilestone) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(milestone).Error; err != nil {
			return err
		}
		// Quest.BudgetMinor is a CLIENT-SET reference amount.
		// Freelancer milestones DO NOT modify it.
		return nil
	})
}

func (r *taskManagementRepository) DeleteMilestone(milestoneID uuid.UUID, questID uuid.UUID) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// 1. Delete associated tasks
		if err := tx.Where("milestone_id = ?", milestoneID).Delete(&models.Task{}).Error; err != nil {
			return err
		}
		// 2. Delete milestone
		if err := tx.Where("id = ?", milestoneID).Delete(&models.QuestMilestone{}).Error; err != nil {
			return err
		}
		// Quest.BudgetMinor stays unchanged — client's reference amount.
		return nil
	})
}

func (r *taskManagementRepository) UpdateMilestoneStatus(milestoneID uuid.UUID, status models.MilestoneStatus, approvedAt *time.Time) error {
	updates := map[string]interface{}{
		"status":     status,
		"updated_at": time.Now(),
	}
	if approvedAt != nil {
		updates["approved_at"] = approvedAt
	} else {
		updates["approved_at"] = nil
	}
	return r.db.Model(&models.QuestMilestone{}).Where("id = ?", milestoneID).Updates(updates).Error
}

func (r *taskManagementRepository) LogMilestoneApproval(log *models.MilestoneApprovalLog) error {
	return r.db.Create(log).Error
}

func (r *taskManagementRepository) UpdateQuestStatus(questID uuid.UUID, status models.QuestStatus) error {
	return r.db.Model(&models.Quest{}).Where("id = ?", questID).Update("status", status).Error
}

// UpsertQuestReview stores the client's review for a quest. A quest keeps ONE
// review: re-approving after a cancellation refreshes the existing row instead
// of inserting a second one (QUEST-101 — quest_id is unique, so a plain insert
// would abort the whole approve transaction on a re-approve).
func (r *taskManagementRepository) UpsertQuestReview(review *models.QuestReview) error {
	return r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "quest_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"client_id", "rating", "feedback", "created_at"}),
	}).Create(review).Error
}

func (r *taskManagementRepository) CreateActivity(activity *models.QuestActivity) error {
	return r.db.Create(activity).Error
}

func (r *taskManagementRepository) GetActivitiesByQuestID(questID uuid.UUID, since *time.Time, limit, offset int) ([]models.QuestActivity, int64, error) {
	var activities []models.QuestActivity
	var total int64

	db := r.db.Model(&models.QuestActivity{}).Where("quest_id = ?", questID)
	if since != nil {
		db = db.Where("created_at >= ?", *since)
	}
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := db.Preload("Actor").
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&activities).Error

	return activities, total, err
}

func (r *taskManagementRepository) GetRecentActivities(questID uuid.UUID, limit int) ([]models.QuestActivity, error) {
	var activities []models.QuestActivity
	err := r.db.
		Where("quest_id = ?", questID).
		Order("created_at DESC").
		Limit(limit).
		Find(&activities).Error
	return activities, err
}

// GetMetrics computes the five KPI cards. Every metric is scoped to
// quests.client_id = caller (optionally one quest) and ignores cancelled
// milestones so the cards match the dashboard donut.
func (r *taskManagementRepository) GetMetrics(clientID uuid.UUID, questID *uuid.UUID) (taskmanagementdto.TaskManagementMetricsResponse, error) {
	var metrics taskmanagementdto.TaskManagementMetricsResponse

	scopedQuest := func() *gorm.DB {
		q := r.db.Model(&models.Quest{}).Where("client_id = ?", clientID)
		if questID != nil && *questID != uuid.Nil {
			q = q.Where("id = ?", *questID)
		}
		return q
	}

	// 1. Active Quests — strictly in_progress so completed quests never inflate
	// the card or the multi-quest banner count.
	var activeQuestsCount int64
	if err := scopedQuest().Where("status = ?", models.QuestStatusInProgress).Count(&activeQuestsCount).Error; err != nil {
		return metrics, err
	}
	metrics.ActiveQuests = int(activeQuestsCount)

	// 2. Completed Quests
	var completedQuestsCount int64
	if err := scopedQuest().Where("status = ?", models.QuestStatusCompleted).Count(&completedQuestsCount).Error; err != nil {
		return metrics, err
	}
	metrics.CompletedQuests = int(completedQuestsCount)

	// Milestone/task scope: the client's engaged quests, minus cancelled milestones.
	milestoneScope := func() *gorm.DB {
		q := r.db.Model(&models.QuestMilestone{}).
			Joins("JOIN quests ON quests.id = quest_milestones.quest_id").
			Where("quests.client_id = ? AND quests.status IN (?, ?)", clientID, models.QuestStatusInProgress, models.QuestStatusCompleted).
			Where("quest_milestones.status <> ?", models.MilestoneStatusCancelled)
		if questID != nil && *questID != uuid.Nil {
			q = q.Where("quests.id = ?", *questID)
		}
		return q
	}
	taskScope := func() *gorm.DB {
		q := r.db.Model(&models.Task{}).
			Joins("JOIN quests ON quests.id = tasks.quest_id").
			Joins("JOIN quest_milestones qm ON qm.id = tasks.milestone_id").
			Where("quests.client_id = ? AND quests.status IN (?, ?)", clientID, models.QuestStatusInProgress, models.QuestStatusCompleted).
			Where("qm.status <> ?", models.MilestoneStatusCancelled)
		if questID != nil && *questID != uuid.Nil {
			q = q.Where("quests.id = ?", *questID)
		}
		return q
	}

	// 3. Milestones — total non-cancelled milestones (matches dashboard donut).
	var milestonesCount int64
	if err := milestoneScope().Count(&milestonesCount).Error; err != nil {
		return metrics, err
	}
	metrics.Milestones = int(milestonesCount)

	// 4. Tasks — total actionable tasks under those milestones.
	var tasksCount int64
	if err := taskScope().Count(&tasksCount).Error; err != nil {
		return metrics, err
	}
	metrics.Tasks = int(tasksCount)

	// 5. Pending Reviews — milestones awaiting client action.
	var pendingReviewsCount int64
	if err := milestoneScope().
		Where("quest_milestones.status IN ?", []models.MilestoneStatus{
			models.MilestoneStatusAwaitingClientReview,
			models.MilestoneStatusSubmittedForRelease,
		}).
		Count(&pendingReviewsCount).Error; err != nil {
		return metrics, err
	}
	metrics.PendingReviews = int(pendingReviewsCount)

	// 6. Tasks In Progress
	var tasksInProgressCount int64
	if err := taskScope().
		Where("tasks.status = ?", models.TaskStatusInProgress).
		Count(&tasksInProgressCount).Error; err != nil {
		return metrics, err
	}
	metrics.TasksInProgress = int(tasksInProgressCount)

	// 7. Upcoming Deadlines — unreleased milestones due within 7 days OR overdue.
	var upcomingDeadlinesCount int64
	cutoff := time.Now().AddDate(0, 0, 7)
	if err := milestoneScope().
		Where("quest_milestones.due_date IS NOT NULL AND quest_milestones.due_date <= ? AND quest_milestones.status <> ?",
			cutoff, models.MilestoneStatusReleased).
		Count(&upcomingDeadlinesCount).Error; err != nil {
		return metrics, err
	}
	metrics.UpcomingDeadlines = int(upcomingDeadlinesCount)

	return metrics, nil
}

// CountAttachmentsByMilestone returns deliverable counts per milestone for a
// quest so the milestones table can show the "View File" eye icon without N+1.
func (r *taskManagementRepository) CountAttachmentsByMilestone(questID uuid.UUID) (map[uuid.UUID]int64, error) {
	type attachmentCount struct {
		MilestoneID uuid.UUID
		Count       int64
	}
	var rows []attachmentCount
	err := r.db.Model(&models.MilestoneAttachment{}).
		Select("milestone_id, COUNT(*) AS count").
		Where("quest_id = ?", questID).
		Group("milestone_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		out[row.MilestoneID] = row.Count
	}
	return out, nil
}

// ClientVerified reports whether the user holds an approved KYC record.
func (r *taskManagementRepository) ClientVerified(userID uuid.UUID) (bool, error) {
	var count int64
	err := r.db.Table("verification_records").
		Where("user_id = ? AND status = ?", userID, models.VerificationApproved).
		Count(&count).Error
	return count > 0, err
}

func (r *taskManagementRepository) CreateTask(task *models.Task) error {
	return r.db.Create(task).Error
}

func (r *taskManagementRepository) GetTaskByID(taskID uuid.UUID) (*models.Task, error) {
	var task models.Task
	err := r.db.Preload("Assignee").Preload("Milestone").Where("id = ?", taskID).First(&task).Error
	if err != nil {
		return nil, err
	}
	return &task, nil
}

func (r *taskManagementRepository) UpdateTaskStatus(taskID uuid.UUID, status models.TaskStatus) error {
	return r.db.Model(&models.Task{}).Where("id = ?", taskID).
		Updates(map[string]interface{}{
			"status":     status,
			"updated_at": time.Now(),
		}).Error
}

func (r *taskManagementRepository) GetQuestByID(questID uuid.UUID) (*models.Quest, error) {
	var quest models.Quest
	err := r.db.
		Preload("Milestones", func(db *gorm.DB) *gorm.DB {
			return db.Order("order_index ASC")
		}).
		Where("id = ?", questID).
		First(&quest).Error
	if err != nil {
		return nil, err
	}
	return &quest, nil
}

// VerifyQuestFullySettled fails unless every RELEASED milestone of the quest has
// its money actually moved (MilestonePayment released + EscrowTransaction
// released). Refunded/cancelled milestones are terminal and must not block the
// others (PAY-004). The joins keep only the LIVE attempt (status <> failed) so a
// stale failed funding retry no longer counts as unsettled. COALESCE makes a
// missing payment/escrow row count as unsettled instead of NULL-comparing to
// false. Kept as one query here so the TMD service needs no money-repository
// wiring.
func (r *taskManagementRepository) VerifyQuestFullySettled(questID uuid.UUID) error {
	var unsettled int64
	err := r.db.Model(&models.QuestMilestone{}).
		Joins("LEFT JOIN milestone_payments mp ON mp.quest_milestone_id = quest_milestones.id AND mp.status <> ?", models.MilestonePaymentFailed).
		Joins("LEFT JOIN escrow_transactions e ON e.quest_milestone_id = quest_milestones.id AND e.status <> ?", models.EscrowStatusFailed).
		Where("quest_milestones.quest_id = ?", questID).
		Where("quest_milestones.status = ?", models.MilestoneStatusReleased).
		Where("COALESCE(mp.status, '') <> ? OR COALESCE(e.status, '') <> ?",
			models.MilestonePaymentReleased,
			models.EscrowStatusReleased,
		).
		Count(&unsettled).Error
	if err != nil {
		return err
	}
	if unsettled > 0 {
		return apperrors.ErrQuestNotFullySettled
	}
	return nil
}

// GetTaskByIDWithQuest loads a task together with its milestone and quest so
// callers can authorize against quest ownership and the accepted party.
func (r *taskManagementRepository) GetTaskByIDWithQuest(taskID uuid.UUID) (*models.Task, error) {
	var task models.Task
	err := r.db.
		Preload("Assignee").
		Preload("Milestone").
		Preload("Milestone.Quest").
		Where("id = ?", taskID).
		First(&task).Error
	if err != nil {
		return nil, err
	}
	return &task, nil
}

// GetTasksByQuest returns every task of a quest in one query (dashboard grouping).
func (r *taskManagementRepository) GetTasksByQuest(questID uuid.UUID) ([]models.Task, error) {
	var tasks []models.Task
	err := r.db.Where("quest_id = ?", questID).
		Preload("Assignee").
		Order("created_at ASC").
		Find(&tasks).Error
	return tasks, err
}
