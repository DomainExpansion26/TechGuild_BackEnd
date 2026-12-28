package repository

import (
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

type FreelancerStats struct {
	CompletedQuests int
	Rating          float64
	ReviewsCount    int
	Verified        bool
}

type QuestApplicationRepository interface {
	Create(app *models.QuestApplication) error
	FindByID(id uuid.UUID) (*models.QuestApplication, error)
	FindByQuestAndFreelancer(questID, freelancerID uuid.UUID) (*models.QuestApplication, error)
	ListByQuestID(questID uuid.UUID, status string) ([]models.QuestApplication, error)

	ListByQuestIDPaginated(questID uuid.UUID, status, search string, limit, offset int) ([]models.QuestApplication, int64, error)

	// CountByStatusForFreelancer returns application counts grouped by status.
	CountByStatusForFreelancer(freelancerID uuid.UUID) (map[string]int64, error)
	// CountByStatusForClient returns application counts grouped by status for quests owned by the client.
	CountByStatusForClient(clientID uuid.UUID) (map[string]int64, error)
	// ListRecentByFreelancer returns the freelancer's latest applications with Quest preloaded.
	ListRecentByFreelancer(freelancerID uuid.UUID, limit int) ([]models.QuestApplication, error)
	GetIndividualProfilesByUserIDs(userIDs []uuid.UUID) (map[uuid.UUID]models.IndividualProfile, error)
	GetAgencyProfilesByUserIDs(userIDs []uuid.UUID) (map[uuid.UUID]models.AgencyProfile, error)
	GetFreelancerStats(userIDs []uuid.UUID) (map[uuid.UUID]FreelancerStats, error)
	Update(app *models.QuestApplication) error
	AcceptApplicationAtomic(
		tx *gorm.DB,
		acceptedApp *models.QuestApplication,
		quest *models.Quest,
		otherApps []models.QuestApplication,
		chat *models.QuestChatChannel,
		activity *models.QuestActivity,
		audit *models.AuditLog,
	) error
}

type questApplicationRepository struct {
	db *gorm.DB
}

func NewQuestApplicationRepository() QuestApplicationRepository {
	return &questApplicationRepository{db: postgres.DB}
}

func NewQuestApplicationRepositoryTx(tx *gorm.DB) QuestApplicationRepository {
	return &questApplicationRepository{db: tx}
}

func (r *questApplicationRepository) Create(app *models.QuestApplication) error {
	return r.db.Create(app).Error
}

func (r *questApplicationRepository) FindByID(id uuid.UUID) (*models.QuestApplication, error) {
	var app models.QuestApplication
	err := r.db.Preload("Freelancer").Preload("Party").First(&app, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &app, nil
}

func (r *questApplicationRepository) FindByQuestAndFreelancer(questID, freelancerID uuid.UUID) (*models.QuestApplication, error) {
	var app models.QuestApplication
	err := r.db.Where("quest_id = ? AND freelancer_id = ?", questID, freelancerID).First(&app).Error
	if err != nil {
		return nil, err
	}
	return &app, nil
}

func (r *questApplicationRepository) ListByQuestID(questID uuid.UUID, status string) ([]models.QuestApplication, error) {
	q := r.db.Where("quest_id = ?", questID)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var apps []models.QuestApplication
	err := q.Preload("Freelancer").Preload("Party").Order("created_at DESC").Find(&apps).Error
	return apps, err
}

func (r *questApplicationRepository) ListByQuestIDPaginated(questID uuid.UUID, status, search string, limit, offset int) ([]models.QuestApplication, int64, error) {
	var apps []models.QuestApplication
	var total int64

	applyFilters := func(q *gorm.DB) *gorm.DB {
		q = q.Where("quest_applications.quest_id = ?", questID)
		if status != "" {
			q = q.Where("quest_applications.status = ?", status)
		}
		if term := strings.ToLower(strings.TrimSpace(search)); term != "" {
			like := "%" + term + "%"
			q = q.Joins("JOIN users AS applicant ON applicant.id = quest_applications.freelancer_id").
				Where("(LOWER(applicant.first_name || ' ' || COALESCE(applicant.last_name, '')) LIKE ? OR LOWER(applicant.email) LIKE ? OR LOWER(quest_applications.cover_letter) LIKE ? OR LOWER(CAST(quest_applications.highlighted_skills AS TEXT)) LIKE ?)", like, like, like, like)
		}
		return q
	}

	if err := applyFilters(r.db.Model(&models.QuestApplication{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query := applyFilters(r.db.Model(&models.QuestApplication{}))
	err := query.
		Select("quest_applications.*").
		Preload("Freelancer").
		Preload("Party").
		Order("quest_applications.created_at DESC").
		Order("quest_applications.id DESC").
		Limit(limit).
		Offset(offset).
		Find(&apps).Error

	return apps, total, err
}

func (r *questApplicationRepository) Update(app *models.QuestApplication) error {
	return r.db.Omit("Quest", "Freelancer", "Party").Save(app).Error
}

// AcceptApplicationAtomic: accept app + reject others + update quest + chat + activity + audit,
// executed on the CALLER's transaction so the quest row lock taken by the service stays held.
func (r *questApplicationRepository) AcceptApplicationAtomic(
	tx *gorm.DB,
	acceptedApp *models.QuestApplication,
	quest *models.Quest,
	otherApps []models.QuestApplication,
	chat *models.QuestChatChannel,
	activity *models.QuestActivity,
	audit *models.AuditLog,
) error {
	if err := tx.Omit("Quest", "Freelancer", "Party").Save(acceptedApp).Error; err != nil {
		return err
	}
	for i := range otherApps {
		if err := tx.Omit("Quest", "Freelancer", "Party").Save(&otherApps[i]).Error; err != nil {
			return err
		}
	}
	if err := tx.Omit("Client", "AssignedFreelancer", "AcceptedParty", "Milestones", "Skills").Save(quest).Error; err != nil {
		return err
	}
	if chat != nil {
		if err := tx.Create(chat).Error; err != nil {
			return err
		}
	}
	if activity != nil {
		if err := tx.Create(activity).Error; err != nil {
			return err
		}
	}
	if audit != nil {
		if err := tx.Create(audit).Error; err != nil {
			return err
		}
	}
	return nil
}

// CountByStatusForFreelancer returns application counts grouped by status.
func (r *questApplicationRepository) CountByStatusForFreelancer(freelancerID uuid.UUID) (map[string]int64, error) {
	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	err := r.db.Model(&models.QuestApplication{}).
		Select("status, COUNT(*) AS count").
		Where("freelancer_id = ?", freelancerID).
		Group("status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, row := range rows {
		out[row.Status] = row.Count
	}
	return out, nil
}

// ListRecentByFreelancer returns the freelancer's latest applications, newest first.
func (r *questApplicationRepository) ListRecentByFreelancer(freelancerID uuid.UUID, limit int) ([]models.QuestApplication, error) {
	if limit <= 0 {
		limit = 5
	}
	var apps []models.QuestApplication
	err := r.db.Preload("Quest").Preload("Quest.Client").
		Where("freelancer_id = ?", freelancerID).
		Order("updated_at DESC").
		Order("id DESC").
		Limit(limit).
		Find(&apps).Error
	return apps, err
}

func (r *questApplicationRepository) CountByStatusForClient(clientID uuid.UUID) (map[string]int64, error) {
	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	err := r.db.Model(&models.QuestApplication{}).
		Select("quest_applications.status AS status, COUNT(*) AS count").
		Joins("JOIN quests ON quests.id = quest_applications.quest_id").
		Where("quests.client_id = ?", clientID).
		Group("quest_applications.status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, row := range rows {
		out[row.Status] = row.Count
	}
	return out, nil
}

func (r *questApplicationRepository) GetIndividualProfilesByUserIDs(userIDs []uuid.UUID) (map[uuid.UUID]models.IndividualProfile, error) {
	out := make(map[uuid.UUID]models.IndividualProfile, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	var profiles []models.IndividualProfile
	if err := r.db.Where("user_id IN ?", userIDs).Find(&profiles).Error; err != nil {
		return out, err
	}
	for _, p := range profiles {
		out[p.UserID] = p
	}
	return out, nil
}

func (r *questApplicationRepository) GetAgencyProfilesByUserIDs(userIDs []uuid.UUID) (map[uuid.UUID]models.AgencyProfile, error) {
	out := make(map[uuid.UUID]models.AgencyProfile, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	var profiles []models.AgencyProfile
	if err := r.db.Where("user_id IN ?", userIDs).Find(&profiles).Error; err != nil {
		return out, err
	}
	for _, p := range profiles {
		out[p.UserID] = p
	}
	return out, nil
}

func (r *questApplicationRepository) GetFreelancerStats(userIDs []uuid.UUID) (map[uuid.UUID]FreelancerStats, error) {
	out := make(map[uuid.UUID]FreelancerStats, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}

	type completedRow struct {
		AssignedFreelancerID uuid.UUID
		Count                int
	}
	var completed []completedRow
	if err := r.db.Model(&models.Quest{}).
		Select("assigned_freelancer_id, COUNT(*) AS count").
		Where("assigned_freelancer_id IN ? AND status = ?", userIDs, models.QuestStatusCompleted).
		Group("assigned_freelancer_id").
		Scan(&completed).Error; err == nil {
		for _, row := range completed {
			s := out[row.AssignedFreelancerID]
			s.CompletedQuests = row.Count
			out[row.AssignedFreelancerID] = s
		}
	}

	type ratingRow struct {
		AssignedFreelancerID uuid.UUID
		AvgRating            float64
		Count                int
	}
	var ratings []ratingRow
	if err := r.db.Model(&models.QuestReview{}).
		Select("quests.assigned_freelancer_id AS assigned_freelancer_id, AVG(quest_reviews.rating) AS avg_rating, COUNT(*) AS count").
		Joins("JOIN quests ON quests.id = quest_reviews.quest_id").
		Where("quests.assigned_freelancer_id IN ?", userIDs).
		Group("quests.assigned_freelancer_id").
		Scan(&ratings).Error; err == nil {
		for _, row := range ratings {
			s := out[row.AssignedFreelancerID]
			s.Rating = row.AvgRating
			s.ReviewsCount = row.Count
			out[row.AssignedFreelancerID] = s
		}
	}

	var verifiedIDs []uuid.UUID
	if err := r.db.Model(&models.VerificationRecord{}).
		Where("user_id IN ? AND status = ?", userIDs, models.VerificationApproved).
		Pluck("user_id", &verifiedIDs).Error; err == nil {
		for _, id := range verifiedIDs {
			s := out[id]
			s.Verified = true
			out[id] = s
		}
	}

	return out, nil
}
