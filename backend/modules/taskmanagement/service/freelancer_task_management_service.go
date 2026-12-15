package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/integrations/cloudinary"
	"techguild-backend/models"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	taskmanagementrepo "techguild-backend/modules/taskmanagement/repository"
	"techguild-backend/utils"
)

// exportPackageTTL is the Deliverable Export Library retention window: a package
// is usable for 14 days, then auto-expires.
const exportPackageTTL = 14 * 24 * time.Hour

// summaryQuestStatuses scopes the summary aggregates to engaged quests. The
// Active Quests KPI itself counts only in_progress rows.
var summaryQuestStatuses = []string{
	string(models.QuestStatusInProgress),
	string(models.QuestStatusCompleted),
}

// FreelancerTaskManagementService is the Solo Freelancer Task Management
// Dashboard (/v1/freelancer/task-management/*). All reads/writes are scoped to
// quests where party_id IS NULL AND assigned_freelancer_id = caller.
type FreelancerTaskManagementService interface {
	GetSummary(freelancerIDStr, questIDStr string) (*taskmanagementdto.FreelancerTMDSummaryResponse, error)
	ListActiveQuests(freelancerIDStr, status, sortBy string, page, limit int) (*taskmanagementdto.FreelancerTMDActiveQuestsResponse, error)
	GetQuestDashboard(freelancerIDStr, questIDStr string) (*taskmanagementdto.FreelancerTMDDashboardResponse, error)
	ListActivities(freelancerIDStr string, days, limit int) (*taskmanagementdto.FreelancerTMDActivitiesResponse, error)
	VerifyDeliverable(freelancerIDStr, milestoneIDStr string, file multipart.File, filename string, size int64) (*taskmanagementdto.FreelancerTMDVerifyResponse, error)
	ExportPackage(freelancerIDStr, milestoneIDStr string, req taskmanagementdto.FreelancerTMDExportPackageBody) (*taskmanagementdto.FreelancerTMDExportPackageItem, error)
	ListExportedPackages(freelancerIDStr, status string, page, limit int) (*taskmanagementdto.FreelancerTMDExportedPackagesResponse, error)
	SubmitWork(freelancerIDStr, milestoneIDStr string, req taskmanagementdto.FreelancerTMDSubmitWorkBody) (*taskmanagementdto.FreelancerTMDSubmitWorkResponse, error)
}

type freelancerTaskManagementService struct {
	repo taskmanagementrepo.FreelancerTaskManagementRepository
}

func NewFreelancerTaskManagementService() FreelancerTaskManagementService {
	return &freelancerTaskManagementService{repo: taskmanagementrepo.NewFreelancerTaskManagementRepository()}
}

func NewFreelancerTaskManagementServiceWithRepo(repo taskmanagementrepo.FreelancerTaskManagementRepository) FreelancerTaskManagementService {
	return &freelancerTaskManagementService{repo: repo}
}

// ============================================================
// Shared helpers
// ============================================================

func parseFreelancerID(idStr string) (uuid.UUID, error) {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return uuid.Nil, apperrors.ErrFreelancerTMDForbidden
	}
	return id, nil
}

func isNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }

func isMilestoneCompleted(m models.QuestMilestone) bool {
	return m.Status == models.MilestoneStatusReleased
}

// isMilestoneInProgress covers every "work started / under client review" state.
func isMilestoneInProgress(m models.QuestMilestone) bool {
	switch m.Status {
	case models.MilestoneStatusAwaitingClientReview,
		models.MilestoneStatusSubmittedForRelease,
		models.MilestoneStatusRevisionRequested,
		models.MilestoneStatusRevisionInProgress,
		models.MilestoneStatusWorkInProgress,
		models.MilestoneStatusFundingPending,
		models.MilestoneStatusFunded:
		return true
	}
	return false
}

func isPendingReviewStatus(status models.MilestoneStatus) bool {
	return status == models.MilestoneStatusAwaitingClientReview ||
		status == models.MilestoneStatusSubmittedForRelease
}

func questPriority(q *models.Quest) string {
	switch q.QuestType {
	case models.QuestTypeEmergency:
		return "high"
	case models.QuestTypeLongTerm:
		return "low"
	default:
		return "medium"
	}
}

func questStart(q *models.Quest) time.Time {
	if q.PublishedAt != nil {
		return *q.PublishedAt
	}
	return q.CreatedAt
}

func questEnd(q *models.Quest) time.Time {
	return questStart(q).AddDate(0, 0, q.TimelineDays)
}

func mapActivities(rows []taskmanagementrepo.ActivityRow) []taskmanagementdto.FreelancerActivityItem {
	out := make([]taskmanagementdto.FreelancerActivityItem, 0, len(rows))
	for i := range rows {
		r := rows[i]
		out = append(out, taskmanagementdto.FreelancerActivityItem{
			ID:         r.ID.String(),
			QuestID:    r.QuestID.String(),
			QuestTitle: r.QuestTitle,
			Type:       r.ActionType,
			Title:      r.Title,
			CreatedAt:  r.CreatedAt,
		})
	}
	return out
}

func criteriaJSON(items []string) datatypes.JSON {
	if items == nil {
		items = []string{}
	}
	b, err := json.Marshal(items)
	if err != nil {
		return datatypes.JSON([]byte("[]"))
	}
	return datatypes.JSON(b)
}

func criteriaFromJSON(raw datatypes.JSON) []string {
	out := []string{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func (s *freelancerTaskManagementService) buildQuestItem(q *models.Quest) (taskmanagementdto.FreelancerActiveQuestItem, error) {
	verified, err := s.repo.ClientVerified(q.ClientID)
	if err != nil {
		return taskmanagementdto.FreelancerActiveQuestItem{}, err
	}

	total, completed := 0, 0
	for _, m := range q.Milestones {
		if m.Status == models.MilestoneStatusCancelled {
			continue
		}
		total++
		if isMilestoneCompleted(m) {
			completed++
		}
	}
	progress := 0
	if total > 0 {
		progress = int(math.Round(float64(completed) / float64(total) * 100))
	}

	start := questStart(q)
	end := questEnd(q)
	startStr := start.Format("2006-01-02")
	endStr := end.Format("2006-01-02")
	daysLeft := int(math.Ceil(end.Sub(time.Now().UTC()).Hours() / 24))
	if daysLeft < 0 {
		daysLeft = 0
	}

	return taskmanagementdto.FreelancerActiveQuestItem{
		ID:                  q.ID.String(),
		Title:               q.Title,
		ClientName:          displayName(&q.Client),
		ClientVerified:      verified,
		Priority:            questPriority(q),
		Status:              string(q.Status),
		StartedOn:           &startStr,
		EndsOn:              &endStr,
		MilestonesCompleted: completed,
		MilestonesTotal:     total,
		HasMilestones:       total > 0,
		ProgressPercent:     progress,
		DaysLeft:            daysLeft,
	}, nil
}

func buildMilestonesOverview(ms []models.QuestMilestone) taskmanagementdto.FreelancerTMDMilestonesOverview {
	var ov taskmanagementdto.FreelancerTMDMilestonesOverview
	total := 0
	for _, m := range ms {
		if m.Status == models.MilestoneStatusCancelled {
			continue
		}
		total++
		switch {
		case isMilestoneCompleted(m):
			ov.Completed++
		case isMilestoneInProgress(m):
			ov.InProgress++
		default:
			ov.Pending++
		}
	}
	if total > 0 {
		ov.CompletedPct = int(math.Round(float64(ov.Completed) / float64(total) * 100))
		ov.InProgressPct = int(math.Round(float64(ov.InProgress) / float64(total) * 100))
		ov.PendingPct = 100 - ov.CompletedPct - ov.InProgressPct
	}
	if ov.PendingPct < 0 {
		ov.PendingPct = 0
	}
	return ov
}

// ============================================================
// Phase 1 - Dashboard & Activity
// ============================================================

func (s *freelancerTaskManagementService) GetSummary(freelancerIDStr, questIDStr string) (*taskmanagementdto.FreelancerTMDSummaryResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}

	var quests []models.Quest
	if strings.TrimSpace(questIDStr) != "" {
		questID, perr := uuid.Parse(strings.TrimSpace(questIDStr))
		if perr != nil {
			return nil, apperrors.ErrFreelancerTMDQuestNotFound
		}
		q, gerr := s.repo.GetSoloQuest(freelancerID, questID)
		if gerr != nil {
			if isNotFound(gerr) {
				return nil, apperrors.ErrFreelancerTMDQuestNotFound
			}
			return nil, gerr
		}
		quests = []models.Quest{*q}
	} else {
		quests, err = s.repo.ListSoloQuestsByStatus(freelancerID, summaryQuestStatuses)
		if err != nil {
			return nil, err
		}
	}

	// Active Quests counts only in_progress quests; completed quests are still
	// aggregated below so their milestones and tasks roll into the totals.
	resp := &taskmanagementdto.FreelancerTMDSummaryResponse{}
	for qi := range quests {
		if quests[qi].Status == models.QuestStatusInProgress {
			resp.ActiveQuests++
		}
		for _, m := range quests[qi].Milestones {
			if m.Status == models.MilestoneStatusCancelled {
				continue
			}
			resp.Milestones.Total++
			switch {
			case isMilestoneCompleted(m):
				resp.Milestones.Completed++
			case isMilestoneInProgress(m):
				resp.Milestones.InProgress++
			default:
				resp.Milestones.Pending++
			}
			if isPendingReviewStatus(m.Status) {
				resp.PendingReviews++
			}
			for _, t := range m.Tasks {
				resp.Tasks.Total++
				switch t.Status {
				case models.TaskStatusCompleted:
					resp.Tasks.Completed++
				case models.TaskStatusInProgress:
					resp.Tasks.InProgress++
				default:
					resp.Tasks.ToDo++
				}
			}
		}
	}

	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	minor, err := s.repo.SumWalletCreditsSince(freelancerID, monthStart)
	if err != nil {
		return nil, err
	}
	resp.EarningsThisMonthMinor = minor
	resp.EarningsThisMonth = utils.PaiseToRupees(minor)
	return resp, nil
}

// ListActiveQuests powers the Multi-Quest Table (My Quest view): a status bucket
// filter plus ordering over derived fields (end date, priority).
func (s *freelancerTaskManagementService) ListActiveQuests(freelancerIDStr, status, sortBy string, page, limit int) (*taskmanagementdto.FreelancerTMDActiveQuestsResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}

	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	offset := (page - 1) * limit

	quests, total, err := s.repo.ListSoloQuestsByStatusPaginated(freelancerID, soloQuestStatuses(status), sortBy, limit, offset)
	if err != nil {
		return nil, err
	}

	resp := &taskmanagementdto.FreelancerTMDActiveQuestsResponse{
		Total:  int(total),
		Page:   page,
		Limit:  limit,
		Quests: make([]taskmanagementdto.FreelancerActiveQuestItem, 0, len(quests)),
	}
	for i := range quests {
		item, ierr := s.buildQuestItem(&quests[i])
		if ierr != nil {
			return nil, ierr
		}
		resp.Quests = append(resp.Quests, item)
	}
	return resp, nil
}

// soloQuestStatuses maps the status bucket query param to DB status values.
// "closed" covers the legacy 'closed' value plus 'cancelled'; "all" drops the
// status predicate entirely.
func soloQuestStatuses(status string) []string {
	switch status {
	case "completed":
		return []string{string(models.QuestStatusCompleted)}
	case "closed":
		return []string{"closed", string(models.QuestStatusCancelled)}
	case "all":
		return nil
	default: // "active"
		return []string{string(models.QuestStatusInProgress)}
	}
}

func priorityRank(q *models.Quest) int {
	switch questPriority(q) {
	case "high":
		return 3
	case "medium":
		return 2
	default:
		return 1
	}
}

func (s *freelancerTaskManagementService) GetQuestDashboard(freelancerIDStr, questIDStr string) (*taskmanagementdto.FreelancerTMDDashboardResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}
	questID, err := uuid.Parse(strings.TrimSpace(questIDStr))
	if err != nil {
		return nil, apperrors.ErrFreelancerTMDQuestNotFound
	}

	quest, err := s.repo.GetSoloQuest(freelancerID, questID)
	if err != nil {
		if isNotFound(err) {
			return nil, apperrors.ErrFreelancerTMDQuestNotFound
		}
		return nil, err
	}

	item, err := s.buildQuestItem(quest)
	if err != nil {
		return nil, err
	}

	rows, err := s.repo.ListActivitiesByQuest(quest.ID, 10)
	if err != nil {
		return nil, err
	}

	return &taskmanagementdto.FreelancerTMDDashboardResponse{
		Quest:              item,
		MilestonesOverview: buildMilestonesOverview(quest.Milestones),
		RecentActivities:   mapActivities(rows),
	}, nil
}

func (s *freelancerTaskManagementService) ListActivities(freelancerIDStr string, days, limit int) (*taskmanagementdto.FreelancerTMDActivitiesResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}
	if days <= 0 {
		days = 7
	}
	if limit <= 0 {
		limit = 20
	}

	since := time.Now().UTC().AddDate(0, 0, -days)
	rows, err := s.repo.ListActivities(freelancerID, since, limit)
	if err != nil {
		return nil, err
	}
	return &taskmanagementdto.FreelancerTMDActivitiesResponse{Activities: mapActivities(rows)}, nil
}

// ============================================================
// Phase 2 - Verification, Export Library & Work Submission
// ============================================================

// evaluateDeliverable scores a submitted file against the milestone tasks. The
// scoring is deterministic: completed tasks count as satisfied requirements, the
// rest stay pending. No file-content parsing runs here.
func evaluateDeliverable(tasks []models.Task) (completed, pending []string) {
	completed = []string{}
	pending = []string{}
	for _, t := range tasks {
		if t.Status == models.TaskStatusCompleted {
			completed = append(completed, t.Title)
		} else {
			pending = append(pending, t.Title)
		}
	}
	return completed, pending
}

func (s *freelancerTaskManagementService) VerifyDeliverable(freelancerIDStr, milestoneIDStr string, file multipart.File, filename string, size int64) (*taskmanagementdto.FreelancerTMDVerifyResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}
	milestoneID, err := uuid.Parse(strings.TrimSpace(milestoneIDStr))
	if err != nil {
		return nil, apperrors.ErrFreelancerTMDMilestoneNotFound
	}
	if size > utils.MaxVerifyUploadBytes {
		return nil, apperrors.ErrFreelancerTMDInvalidFile
	}

	milestone, _, err := s.repo.GetSoloMilestone(freelancerID, milestoneID)
	if err != nil {
		if isNotFound(err) {
			return nil, apperrors.ErrFreelancerTMDMilestoneNotFound
		}
		return nil, err
	}

	url, err := cloudinary.UploadDeliverableToCloudinary(file, filename)
	if err != nil {
		return nil, err
	}

	completed, pending := evaluateDeliverable(milestone.Tasks)
	completedPct := 0
	if n := len(completed) + len(pending); n > 0 {
		completedPct = int(math.Round(float64(len(completed)) / float64(n) * 100))
	}

	return &taskmanagementdto.FreelancerTMDVerifyResponse{
		MilestoneID:      milestone.ID.String(),
		CompletedPercent: completedPct,
		PendingPercent:   100 - completedPct,
		CompletedItems:   completed,
		PendingItems:     pending,
		TempUploadURL:    url,
	}, nil
}

func (s *freelancerTaskManagementService) packageItem(p *models.MilestoneExportPackage) taskmanagementdto.FreelancerTMDExportPackageItem {
	return taskmanagementdto.FreelancerTMDExportPackageItem{
		ID:                  p.ID.String(),
		QuestID:             p.QuestID.String(),
		MilestoneID:         p.MilestoneID.String(),
		FileName:            p.FileName,
		StorageURL:          p.StorageURL,
		VerificationPercent: p.VerificationPercent,
		CompletedItems:      criteriaFromJSON(p.CompletedCriteria),
		PendingItems:        criteriaFromJSON(p.PendingCriteria),
		Status:              p.Status,
		ExpiresAt:           p.ExpiresAt,
		CreatedAt:           p.CreatedAt,
	}
}

func (s *freelancerTaskManagementService) ExportPackage(freelancerIDStr, milestoneIDStr string, req taskmanagementdto.FreelancerTMDExportPackageBody) (*taskmanagementdto.FreelancerTMDExportPackageItem, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}
	milestoneID, err := uuid.Parse(strings.TrimSpace(milestoneIDStr))
	if err != nil {
		return nil, apperrors.ErrFreelancerTMDMilestoneNotFound
	}

	milestone, quest, err := s.repo.GetSoloMilestone(freelancerID, milestoneID)
	if err != nil {
		if isNotFound(err) {
			return nil, apperrors.ErrFreelancerTMDMilestoneNotFound
		}
		return nil, err
	}

	pct := req.VerificationPercent
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}

	pkg := &models.MilestoneExportPackage{
		QuestID:             quest.ID,
		MilestoneID:         milestone.ID,
		FreelancerID:        freelancerID,
		FileName:            strings.TrimSpace(req.FileName),
		StorageURL:          strings.TrimSpace(req.TempUploadURL),
		VerificationPercent: pct,
		CompletedCriteria:   criteriaJSON(req.CompletedItems),
		PendingCriteria:     criteriaJSON(req.PendingItems),
		Status:              models.ExportPackageStatusReadyToUpload,
		ExpiresAt:           time.Now().UTC().Add(exportPackageTTL),
	}
	if err := s.repo.CreateExportPackage(pkg); err != nil {
		return nil, fmt.Errorf("failed to create export package: %w", err)
	}
	item := s.packageItem(pkg)
	return &item, nil
}

func (s *freelancerTaskManagementService) ListExportedPackages(freelancerIDStr, status string, page, limit int) (*taskmanagementdto.FreelancerTMDExportedPackagesResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(status) == "" {
		status = "all"
	}

	if page < 1 {
		page = 1
	}

	if limit < 1 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	offset := (page - 1) * limit

	if err := s.repo.ExpireOverduePackages(freelancerID, time.Now().UTC()); err != nil {
		return nil, err
	}
	pkgs, total, err := s.repo.ListExportPackagesPaginated(freelancerID, status, limit, offset)
	if err != nil {
		return nil, err
	}

	items := make([]taskmanagementdto.FreelancerTMDExportPackageItem, 0, len(pkgs))
	for i := range pkgs {
		items = append(items, s.packageItem(&pkgs[i]))
	}
	return &taskmanagementdto.FreelancerTMDExportedPackagesResponse{
		Packages: items,
		Total:    int(total),
		Page:     page,
		Limit:    limit,
	}, nil
}

// submissionTargetStatus resolves the milestone state a work submission lands in.
//
// The payments release state machine accepts a release submission only from
// work_in_progress and /release then requires submitted_for_release, so work
// submission is gated on work_in_progress and lands in submitted_for_release.
// work_in_progress is only reachable once funding completes, which sets it when
// escrow is held — so this gate also enforces the escrow-funded precondition.
func submissionTargetStatus(status models.MilestoneStatus) (models.MilestoneStatus, error) {
	if status == models.MilestoneStatusWorkInProgress {
		return models.MilestoneStatusSubmittedForRelease, nil
	}
	return "", apperrors.ErrFreelancerTMDInvalidState
}

func newDeliverableAttachment(questID, milestoneID, uploaderID uuid.UUID, url, name, fileType string) *models.MilestoneAttachment {
	return &models.MilestoneAttachment{
		ID:            uuid.New(),
		QuestID:       questID,
		MilestoneID:   milestoneID,
		UploadedByID:  uploaderID,
		FileURL:       url,
		FileName:      name,
		FileType:      fileType,
		FileSizeBytes: 0,
		CreatedAt:     time.Now().UTC(),
	}
}

func (s *freelancerTaskManagementService) SubmitWork(freelancerIDStr, milestoneIDStr string, req taskmanagementdto.FreelancerTMDSubmitWorkBody) (*taskmanagementdto.FreelancerTMDSubmitWorkResponse, error) {
	freelancerID, err := parseFreelancerID(freelancerIDStr)
	if err != nil {
		return nil, err
	}
	milestoneID, err := uuid.Parse(strings.TrimSpace(milestoneIDStr))
	if err != nil {
		return nil, apperrors.ErrFreelancerTMDMilestoneNotFound
	}

	milestone, quest, err := s.repo.GetSoloMilestone(freelancerID, milestoneID)
	if err != nil {
		if isNotFound(err) {
			return nil, apperrors.ErrFreelancerTMDMilestoneNotFound
		}
		return nil, err
	}

	var externalLink string
	if req.ExternalLink != nil {
		externalLink = strings.TrimSpace(*req.ExternalLink)
	}
	media := make([]string, 0, len(req.MediaURLs))
	for _, u := range req.MediaURLs {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			media = append(media, trimmed)
		}
	}
	packageIDStr := strings.TrimSpace(derefString(req.PackageID))
	if packageIDStr == "" && externalLink == "" && len(media) == 0 {
		return nil, apperrors.ErrFreelancerTMDNoDeliverable
	}

	target, err := submissionTargetStatus(milestone.Status)
	if err != nil {
		return nil, err
	}

	var pkg *models.MilestoneExportPackage
	if packageIDStr != "" {
		pid, perr := uuid.Parse(packageIDStr)
		if perr != nil {
			return nil, apperrors.ErrFreelancerTMDInvalidPackage
		}
		p, gerr := s.repo.GetExportPackage(pid)
		if gerr != nil {
			if isNotFound(gerr) {
				return nil, apperrors.ErrFreelancerTMDInvalidPackage
			}
			return nil, gerr
		}
		if p.FreelancerID != freelancerID || p.MilestoneID != milestone.ID || p.Status != models.ExportPackageStatusReadyToUpload {
			return nil, apperrors.ErrFreelancerTMDInvalidPackage
		}
		pkg = p
	}

	deliverableIDs := []string{}
	var usedPackageID string
	err = s.repo.WithTransaction(func(tx taskmanagementrepo.FreelancerTaskManagementRepository) error {
		if pkg != nil {
			if uerr := tx.UpdatePackageStatus(pkg.ID, models.ExportPackageStatusUsed); uerr != nil {
				return uerr
			}
			usedPackageID = pkg.ID.String()
			att := newDeliverableAttachment(quest.ID, milestone.ID, freelancerID, pkg.StorageURL, pkg.FileName, "package")
			if aerr := tx.CreateAttachment(att); aerr != nil {
				return aerr
			}
			deliverableIDs = append(deliverableIDs, att.ID.String())
		}
		if externalLink != "" {
			att := newDeliverableAttachment(quest.ID, milestone.ID, freelancerID, externalLink, "External deliverable link", "link")
			if aerr := tx.CreateAttachment(att); aerr != nil {
				return aerr
			}
			deliverableIDs = append(deliverableIDs, att.ID.String())
		}
		for _, u := range media {
			att := newDeliverableAttachment(quest.ID, milestone.ID, freelancerID, u, path.Base(u), "media")
			if aerr := tx.CreateAttachment(att); aerr != nil {
				return aerr
			}
			deliverableIDs = append(deliverableIDs, att.ID.String())
		}
		if uerr := tx.UpdateMilestoneStatus(milestone.ID, models.MilestoneStatusWorkInProgress, target); uerr != nil {
			return uerr
		}
		return tx.CreateActivity(&models.QuestActivity{
			QuestID:     quest.ID,
			MilestoneID: &milestone.ID,
			ActorID:     freelancerID,
			ActionType:  models.ActivityMilestoneSubmittedForRelease,
			Title:       fmt.Sprintf("Deliverable submitted for release: %s", milestone.Title),
			Description: fmt.Sprintf("Work submitted; milestone moved to %s", target),
		})
	})
	if err != nil {
		if isNotFound(err) {
			return nil, apperrors.ErrFreelancerTMDInvalidState
		}
		return nil, err
	}

	return &taskmanagementdto.FreelancerTMDSubmitWorkResponse{
		MilestoneID:    milestone.ID.String(),
		Status:         string(target),
		Message:        "Deliverables submitted for release review",
		PackageID:      usedPackageID,
		DeliverableIDs: deliverableIDs,
	}, nil
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
