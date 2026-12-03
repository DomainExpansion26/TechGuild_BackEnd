package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"techguild-backend/apperrors"
	partyrepo "techguild-backend/modules/party/repository"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardrepo "techguild-backend/modules/questboard/repository"
	taskmanagementrepo "techguild-backend/modules/taskmanagement/repository"
	"time"

	"techguild-backend/config"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// ============================================================
// Service errors
// ============================================================

var ()

// ============================================================
// Service
// ============================================================

type QuestMilestoneService interface {
	// Freelancer actions
	CreateMilestone(userID, questIDStr string, req questboarddto.CreateQuestMilestoneBody) (*questboarddto.MilestoneDetailResponse, error)
	UpdateMilestone(userID, questIDStr, milestoneIDStr string, req questboarddto.UpdateQuestMilestoneBody) (*questboarddto.MilestoneDetailResponse, error)
	DeleteMilestone(userID, questIDStr, milestoneIDStr string) error
	SendForReview(userID, questIDStr, milestoneIDStr string, req questboarddto.SendForReviewBody) (*questboarddto.MilestoneDetailResponse, error)
	ResubmitAfterRevision(userID, questIDStr, milestoneIDStr string, req questboarddto.SendForReviewBody) (*questboarddto.MilestoneDetailResponse, error)

	// Client actions
	ApproveMilestone(userID, questIDStr, milestoneIDStr string, req questboarddto.ApproveMilestoneBody) (*questboarddto.MilestoneDetailResponse, error)
	RequestRevision(userID, questIDStr, milestoneIDStr string, req questboarddto.RequestMilestoneRevisionBody) (*questboarddto.MilestoneDetailResponse, error)
	CancelApproval(userID, questIDStr, milestoneIDStr string, req questboarddto.CancelMilestoneApprovalBody) (*questboarddto.MilestoneDetailResponse, error)

	// Read
	GetMilestone(userID, questIDStr, milestoneIDStr string) (*questboarddto.MilestoneDetailResponse, error)
	ListMilestones(userID, questIDStr string) (*questboarddto.ListQuestMilestonesResponse, error)
	GetRevisions(userID, questIDStr, milestoneIDStr string) (*questboarddto.GetMilestoneRevisionsResponse, error)

	SubmitRoadmap(userID, questIDStr string, req questboarddto.SubmitRoadmapBody) (int64, error)
	ApproveRoadmap(userID, questIDStr string, req questboarddto.ApproveRoadmapBody) (int64, error)
}

type questMilestoneService struct {
	cfg           *config.Config
	milestoneRepo questboardrepo.QuestMilestoneRepository
	questRepo     questboardrepo.QuestRepository
	activityRepo  taskmanagementrepo.TaskManagementRepository
	partyRepo     *partyrepo.PartyRepository
}

func NewQuestMilestoneService(cfg *config.Config) QuestMilestoneService {
	return &questMilestoneService{
		cfg:           cfg,
		milestoneRepo: questboardrepo.NewQuestMilestoneRepository(),
		questRepo:     questboardrepo.NewQuestRepository(),
		activityRepo:  taskmanagementrepo.NewTaskManagementRepository(),
		partyRepo:     partyrepo.NewPartyRepository(),
	}
}

// ============================================================
// 1. CREATE MILESTONE (freelancer)
// ============================================================

func (s *questMilestoneService) CreateMilestone(
	userID, questIDStr string,
	req questboarddto.CreateQuestMilestoneBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}

	// Load quest
	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}

	// Only assigned freelancer can create milestones
	if quest.AssignedFreelancerID == nil || *quest.AssignedFreelancerID != userUUID {
		return nil, apperrors.ErrQMSNotAssignedFreelancer
	}

	// Quest must be in progress
	if quest.Status != models.QuestStatusInProgress {
		return nil, apperrors.ErrQMSQuestNotInProgress
	}

	// Validate
	title := strings.TrimSpace(req.Title)
	if len(title) < 2 {
		return nil, apperrors.ErrQMSTitleRequired
	}
	if req.Amount <= 0 {
		return nil, apperrors.ErrQMSAmountRequired
	}

	// Get next order index
	maxOrder, err := s.milestoneRepo.GetMaxOrderIndex(questUUID)
	if err != nil {
		return nil, err
	}

	// Reject an inverted date range before it can be persisted.
	if req.StartDate != nil && req.DueDate != nil && req.DueDate.Before(*req.StartDate) {
		return nil, apperrors.ErrQMSInvalidDateRange
	}

	// Compute due days
	dueDays := req.DueDays
	if dueDays <= 0 {
		if req.StartDate != nil && req.DueDate != nil && req.DueDate.After(*req.StartDate) {
			dueDays = int(req.DueDate.Sub(*req.StartDate).Hours() / 24)
		} else {
			dueDays = 7
		}
	}

	// Build milestone
	milestone := &models.QuestMilestone{
		QuestID:     questUUID,
		CreatedByID: userUUID,
		Title:       title,
		Description: strings.TrimSpace(req.Description),
		AmountMinor: utils.RupeesToPaise(req.Amount),
		DueDays:     dueDays,
		OrderIndex:  maxOrder + 1,
		Status:      models.MilestoneStatusDraft,
		StartDate:   req.StartDate,
		DueDate:     req.DueDate,
	}

	// Build tasks (optional)
	var tasks []models.Task
	for _, t := range req.Tasks {
		assignee, err := s.resolveTaskAssignee(quest, t.AssigneeID, userUUID)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, models.Task{
			MilestoneID: milestone.ID,
			QuestID:     questUUID,
			Title:       strings.TrimSpace(t.Title),
			Description: strings.TrimSpace(t.Description),
			StartDate:   t.StartDate,
			EndDate:     t.EndDate,
			AssigneeID:  assignee,
			Status:      models.TaskStatusToDo,
		})
	}

	// Persist atomically
	if err := s.milestoneRepo.CreateWithTasks(milestone, tasks); err != nil {
		return nil, fmt.Errorf("failed to create milestone: %w", err)
	}

	// Activity log
	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneCreated,
		Title:       fmt.Sprintf("Milestone '%s' Created", milestone.Title),
		Description: fmt.Sprintf("Freelancer created milestone for ₹%.2f", utils.PaiseToRupees(milestone.AmountMinor)),
	})

	// Reload for response
	reloaded, err := s.milestoneRepo.FindByID(milestone.ID)
	if err != nil {
		return nil, err
	}
	resp := s.toDetailResponse(reloaded, nil)
	return &resp, nil
}

// ============================================================
// 2. UPDATE MILESTONE (freelancer)
// ============================================================

func (s *questMilestoneService) UpdateMilestone(
	userID, questIDStr, milestoneIDStr string,
	req questboarddto.UpdateQuestMilestoneBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	// Load milestone
	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	// Ownership check
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	quest, err := s.requireTeamLead(milestone.QuestID, userUUID)
	if err != nil {
		return nil, err
	}

	// Only draft or revision_in_progress can be edited
	if milestone.Status != models.MilestoneStatusDraft &&
		milestone.Status != models.MilestoneStatusRevisionInProgress &&
		milestone.Status != models.MilestoneStatusRevisionRequested {
		return nil, apperrors.ErrQMSCannotEdit
	}

	// Apply updates (partial)
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if len(t) < 2 {
			return nil, apperrors.ErrQMSTitleRequired
		}
		milestone.Title = t
	}
	if req.Description != nil {
		milestone.Description = strings.TrimSpace(*req.Description)
	}
	if req.Amount != nil {
		if *req.Amount <= 0 {
			return nil, apperrors.ErrQMSAmountRequired
		}
		milestone.AmountMinor = utils.RupeesToPaise(*req.Amount)
	}
	// Validate the EFFECTIVE range (incoming value, else the persisted one).
	effectiveStart := milestone.StartDate
	if req.StartDate != nil {
		effectiveStart = req.StartDate
	}
	effectiveDue := milestone.DueDate
	if req.DueDate != nil {
		effectiveDue = req.DueDate
	}
	if effectiveStart != nil && effectiveDue != nil && effectiveDue.Before(*effectiveStart) {
		return nil, apperrors.ErrQMSInvalidDateRange
	}

	if req.StartDate != nil {
		milestone.StartDate = req.StartDate
	}
	if req.DueDate != nil {
		milestone.DueDate = req.DueDate
	}
	if req.DueDays != nil {
		milestone.DueDays = *req.DueDays
	}

	// If we were in revision_requested, move to revision_in_progress
	if milestone.Status == models.MilestoneStatusRevisionRequested {
		milestone.Status = models.MilestoneStatusRevisionInProgress
	}

	patchSet, err := s.buildTaskPatchSet(quest, req.Tasks, req.DeleteTaskIDs, userUUID)
	if err != nil {
		return nil, err
	}
	if err := s.milestoneRepo.UpdateWithTasks(milestone, patchSet); err != nil {
		return nil, fmt.Errorf("failed to update milestone: %w", err)
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneRevisionInProgress,
		Title:       fmt.Sprintf("Milestone '%s' Updated", milestone.Title),
		Description: "Freelancer updated milestone details",
	})

	reloaded, err := s.milestoneRepo.FindByID(milestone.ID)
	if err != nil {
		return nil, err
	}
	resp := s.toDetailResponse(reloaded, nil)
	return &resp, nil
}

// ============================================================
// 3. DELETE MILESTONE (freelancer)
// ============================================================

func (s *questMilestoneService) DeleteMilestone(userID, questIDStr, milestoneIDStr string) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return apperrors.ErrQMSMilestoneNotFound
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return apperrors.ErrQMSMilestoneNotFound
	}
	if _, err := s.requireTeamLead(milestone.QuestID, userUUID); err != nil {
		return err
	}

	// Only draft can be deleted
	if milestone.Status != models.MilestoneStatusDraft {
		return apperrors.ErrQMSCannotDelete
	}

	if err := s.milestoneRepo.Delete(milestoneUUID); err != nil {
		return err
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneDeleted,
		Title:       fmt.Sprintf("Milestone '%s' Deleted", milestone.Title),
		Description: "Freelancer deleted draft milestone",
	})
	return nil
}

// ============================================================
// 4. SEND FOR REVIEW (freelancer) — draft → awaiting_client_review
// ============================================================

func (s *questMilestoneService) SendForReview(
	userID, questIDStr, milestoneIDStr string,
	req questboarddto.SendForReviewBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if _, err := s.requireTeamLead(milestone.QuestID, userUUID); err != nil {
		return nil, err
	}

	// Only draft can be sent
	if milestone.Status != models.MilestoneStatusDraft {
		return nil, apperrors.ErrQMSInvalidState
	}

	// Amount must be > 0
	if milestone.AmountMinor <= 0 {
		return nil, apperrors.ErrQMSAmountRequired
	}

	if err := s.milestoneRepo.UpdateStatus(
		milestone.ID,
		models.MilestoneStatusAwaitingClientReview,
	); err != nil {
		return nil, err
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneSentForReview,
		Title:       fmt.Sprintf("Milestone '%s' Sent for Review", milestone.Title),
		Description: req.Note,
	})

	milestone.Status = models.MilestoneStatusAwaitingClientReview
	resp := s.toDetailResponse(milestone, nil)
	return &resp, nil
}

// ============================================================
// 5. RESUBMIT AFTER REVISION (freelancer) — revision_in_progress → awaiting_client_review
// ============================================================

func (s *questMilestoneService) ResubmitAfterRevision(
	userID, questIDStr, milestoneIDStr string,
	req questboarddto.SendForReviewBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if _, err := s.requireTeamLead(milestone.QuestID, userUUID); err != nil {
		return nil, err
	}

	// Can only resubmit from revision states
	if milestone.Status != models.MilestoneStatusRevisionInProgress &&
		milestone.Status != models.MilestoneStatusRevisionRequested {
		return nil, apperrors.ErrQMSInvalidState
	}

	if err := s.milestoneRepo.UpdateStatus(
		milestone.ID,
		models.MilestoneStatusAwaitingClientReview,
	); err != nil {
		return nil, err
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneResubmitted,
		Title:       fmt.Sprintf("Milestone '%s' Resubmitted", milestone.Title),
		Description: req.Note,
	})

	milestone.Status = models.MilestoneStatusAwaitingClientReview
	resp := s.toDetailResponse(milestone, nil)
	return &resp, nil
}

// ============================================================
// 6. APPROVE MILESTONE (client) — awaiting_client_review → agreed
// ============================================================

func (s *questMilestoneService) ApproveMilestone(
	userID, questIDStr, milestoneIDStr string,
	req questboarddto.ApproveMilestoneBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	if quest.ClientID != userUUID {
		return nil, apperrors.ErrQMSNotQuestClient
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	if milestone.Status != models.MilestoneStatusAwaitingClientReview {
		return nil, apperrors.ErrQMSInvalidState
	}

	now := time.Now()
	if err := s.milestoneRepo.UpdateStatusWithTimestamp(
		milestone.ID,
		models.MilestoneStatusAgreed,
		"agreed_at",
		now,
	); err != nil {
		return nil, err
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneAgreed,
		Title:       fmt.Sprintf("Milestone '%s' Approved", milestone.Title),
		Description: req.Feedback,
	})

	milestone.Status = models.MilestoneStatusAgreed
	milestone.AgreedAt = &now
	resp := s.toDetailResponse(milestone, nil)
	// Deep-link the client success modal to the next milestone awaiting funding.
	if next, nerr := s.milestoneRepo.FindNextUnfunded(questUUID); nerr == nil && next != nil {
		nextID := next.ID.String()
		resp.NextUnfundedMilestoneID = &nextID
	}
	return &resp, nil
}

// ============================================================
// 7. REQUEST REVISION (client) — awaiting_client_review → revision_requested
// ============================================================

func (s *questMilestoneService) RequestRevision(
	userID, questIDStr, milestoneIDStr string,
	req questboarddto.RequestMilestoneRevisionBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	note := strings.TrimSpace(req.Note)
	if len(note) < 5 {
		return nil, apperrors.ErrQMSRevisionNoteRequired
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	if quest.ClientID != userUUID {
		return nil, apperrors.ErrQMSNotQuestClient
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	// Pre-work review rejects back to revision_requested; post-delivery review
	// rejects back to work_in_progress so the freelancer can re-submit work
	// (work_in_progress -> submitted_for_release -> release).
	var targetStatus models.MilestoneStatus
	switch milestone.Status {
	case models.MilestoneStatusAwaitingClientReview:
		targetStatus = models.MilestoneStatusRevisionRequested
	case models.MilestoneStatusSubmittedForRelease:
		targetStatus = models.MilestoneStatusWorkInProgress
	default:
		return nil, apperrors.ErrQMSInvalidState
	}

	attachmentURLs, err := normalizeAttachmentURLs(req.AttachmentURL, req.AttachmentURLs)
	if err != nil {
		return nil, err
	}

	// Atomic: create revision entry + update milestone status + increment count
	err = s.milestoneRepo.WithTransaction(func(txRepo questboardrepo.QuestMilestoneRepository) error {
		maxRound, err := txRepo.GetMaxRevisionRound(milestone.ID)
		if err != nil {
			return err
		}

		firstURL := ""
		if len(attachmentURLs) > 0 {
			firstURL = attachmentURLs[0]
		}

		rev := &models.MilestoneRevision{
			MilestoneID:         milestone.ID,
			RequestedByID:       userUUID,
			TitleSnapshot:       milestone.Title,
			DescriptionSnapshot: milestone.Description,
			AmountMinorSnapshot: milestone.AmountMinor,
			Note:                note,
			AttachmentURL:       firstURL,
			AttachmentURLs:      encodeAttachmentURLs(attachmentURLs),
			RoundNumber:         maxRound + 1,
		}
		if err := txRepo.CreateRevision(rev); err != nil {
			return err
		}

		now := time.Now()
		milestone.Status = targetStatus
		milestone.RevisionCount = maxRound + 1
		milestone.LastRevisionAt = &now
		milestone.ClientFeedback = note

		return txRepo.Update(milestone)
	})
	if err != nil {
		return nil, fmt.Errorf("failed to request revision: %w", err)
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneRevisionRequested,
		Title:       fmt.Sprintf("Revision Requested for '%s'", milestone.Title),
		Description: note,
	})

	resp := s.toDetailResponse(milestone, nil)
	return &resp, nil
}

// ============================================================
// 7b. CANCEL MILESTONE APPROVAL (client, pre-funding)
// agreed -> awaiting_client_review
// ============================================================

func (s *questMilestoneService) CancelApproval(
	userID, questIDStr, milestoneIDStr string,
	req questboarddto.CancelMilestoneApprovalBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	if quest.ClientID != userUUID {
		return nil, apperrors.ErrQMSNotQuestClient
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	// Only the approved-but-unfunded state can be cancelled. "agreed" is the
	// post-approval pre-escrow state; funded/work_in_progress means money has
	// already moved.
	if milestone.Status != models.MilestoneStatusAgreed {
		return nil, apperrors.ErrQMSCancelApprovalConflict
	}

	ok, err := s.milestoneRepo.UpdateStatusCAS(
		milestone.ID,
		models.MilestoneStatusAgreed,
		models.MilestoneStatusAwaitingClientReview,
	)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperrors.ErrQMSCancelApprovalConflict
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneApprovalCancelled,
		Title:       fmt.Sprintf("Milestone '%s' Approval Cancelled", milestone.Title),
		Description: strings.TrimSpace(req.Reason),
	})

	milestone.Status = models.MilestoneStatusAwaitingClientReview
	milestone.AgreedAt = nil
	resp := s.toDetailResponse(milestone, nil)
	return &resp, nil
}

// ============================================================
// 8. GET MILESTONE
// ============================================================

func (s *questMilestoneService) GetMilestone(
	userID, questIDStr, milestoneIDStr string,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}

	// Access: client OR assigned freelancer
	isClient := quest.ClientID == userUUID
	isFreelancer := quest.AssignedFreelancerID != nil && *quest.AssignedFreelancerID == userUUID
	if !isClient && !isFreelancer {
		return nil, apperrors.ErrQMSUnauthorized
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	revisions, _ := s.milestoneRepo.GetRevisionsByMilestone(milestoneUUID)

	resp := s.toDetailResponse(milestone, revisions)
	return &resp, nil
}

// ============================================================
// 9. LIST MILESTONES
// ============================================================

func (s *questMilestoneService) ListMilestones(
	userID, questIDStr string,
) (*questboarddto.ListQuestMilestonesResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}

	isClient := quest.ClientID == userUUID
	isFreelancer := quest.AssignedFreelancerID != nil && *quest.AssignedFreelancerID == userUUID
	if !isClient && !isFreelancer {
		return nil, apperrors.ErrQMSUnauthorized
	}

	milestones, err := s.milestoneRepo.FindByQuestID(questUUID)
	if err != nil {
		return nil, err
	}

	items := make([]questboarddto.MilestoneSummaryItem, 0, len(milestones))
	for _, m := range milestones {
		items = append(items, questboarddto.MilestoneSummaryItem{
			ID:            m.ID.String(),
			Title:         m.Title,
			Description:   m.Description,
			AmountMinor:   m.AmountMinor,
			Amount:        utils.PaiseToRupees(m.AmountMinor),
			Currency:      "INR",
			DueDays:       m.DueDays,
			OrderIndex:    m.OrderIndex,
			Status:        string(m.Status),
			TaskCount:     len(m.Tasks),
			RevisionCount: m.RevisionCount,
			StartDate:     m.StartDate,
			DueDate:       m.DueDate,
			CreatedAt:     m.CreatedAt,
			UpdatedAt:     m.UpdatedAt,
		})
	}

	return &questboarddto.ListQuestMilestonesResponse{
		Milestones: items,
		Total:      len(items),
		Currency:   "INR",
	}, nil
}

// ============================================================
// 10. GET REVISIONS
// ============================================================

func (s *questMilestoneService) GetRevisions(
	userID, questIDStr, milestoneIDStr string,
) (*questboarddto.GetMilestoneRevisionsResponse, error) {

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	isClient := quest.ClientID == userUUID
	isFreelancer := quest.AssignedFreelancerID != nil && *quest.AssignedFreelancerID == userUUID
	if !isClient && !isFreelancer {
		return nil, apperrors.ErrQMSUnauthorized
	}

	// A milestone id belonging to another quest must not leak its revision history.
	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil || milestone == nil || milestone.QuestID != questUUID {
		return nil, apperrors.ErrQMSMilestoneNotFound
	}

	revisions, err := s.milestoneRepo.GetRevisionsByMilestone(milestoneUUID)
	if err != nil {
		return nil, err
	}

	items := make([]questboarddto.RevisionItem, 0, len(revisions))
	for _, r := range revisions {
		requesterName := ""
		requesterRole := ""
		if r.RequestedBy.ID != uuid.Nil {
			requesterName = r.RequestedBy.FirstName + " " + r.RequestedBy.LastName
		}
		if r.RequestedByID == quest.ClientID {
			requesterRole = "client"
		} else if quest.AssignedFreelancerID != nil && r.RequestedByID == *quest.AssignedFreelancerID {
			requesterRole = "freelancer"
		}

		items = append(items, questboarddto.RevisionItem{
			ID:                  r.ID.String(),
			RequestedByID:       r.RequestedByID.String(),
			RequestedByName:     requesterName,
			RequestedByRole:     requesterRole,
			TitleSnapshot:       r.TitleSnapshot,
			DescriptionSnapshot: r.DescriptionSnapshot,
			AmountMinorSnapshot: r.AmountMinorSnapshot,
			Note:                r.Note,
			AttachmentURL:       r.AttachmentURL,
			RoundNumber:         r.RoundNumber,
			CreatedAt:           r.CreatedAt,
		})
	}

	return &questboarddto.GetMilestoneRevisionsResponse{
		MilestoneID: milestoneUUID.String(),
		Total:       len(items),
		Revisions:   items,
	}, nil
}

// ============================================================
// Helper — convert model → DTO
// ============================================================

func (s *questMilestoneService) toDetailResponse(
	m *models.QuestMilestone,
	revisions []models.MilestoneRevision,
) questboarddto.MilestoneDetailResponse {

	resp := questboarddto.MilestoneDetailResponse{
		ID:             m.ID.String(),
		QuestID:        m.QuestID.String(),
		CreatedByID:    m.CreatedByID.String(),
		Title:          m.Title,
		Description:    m.Description,
		AmountMinor:    m.AmountMinor,
		Amount:         utils.PaiseToRupees(m.AmountMinor),
		Currency:       "INR",
		DueDays:        m.DueDays,
		OrderIndex:     m.OrderIndex,
		Status:         string(m.Status),
		RevisionCount:  m.RevisionCount,
		ClientFeedback: m.ClientFeedback,
		StartDate:      m.StartDate,
		DueDate:        m.DueDate,
		AgreedAt:       m.AgreedAt,
		FundedAt:       m.FundedAt,
		ReleasedAt:     m.ReleasedAt,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}

	// Tasks
	tasks := make([]questboarddto.MilestoneTaskSummary, 0, len(m.Tasks))
	for _, t := range m.Tasks {
		tasks = append(tasks, questboarddto.MilestoneTaskSummary{
			ID:          t.ID.String(),
			Title:       t.Title,
			Description: t.Description,
			Status:      string(t.Status),
			StartDate:   t.StartDate,
			EndDate:     t.EndDate,
		})
	}
	resp.Tasks = tasks

	// Revisions
	if len(revisions) > 0 {
		items := make([]questboarddto.RevisionItem, 0, len(revisions))
		for _, r := range revisions {
			requesterName := ""
			if r.RequestedBy.ID != uuid.Nil {
				requesterName = r.RequestedBy.FirstName + " " + r.RequestedBy.LastName
			}
			items = append(items, questboarddto.RevisionItem{
				ID:                  r.ID.String(),
				RequestedByID:       r.RequestedByID.String(),
				RequestedByName:     requesterName,
				TitleSnapshot:       r.TitleSnapshot,
				DescriptionSnapshot: r.DescriptionSnapshot,
				AmountMinorSnapshot: r.AmountMinorSnapshot,
				Note:                r.Note,
				AttachmentURL:       r.AttachmentURL,
				AttachmentURLs:      decodeAttachmentURLs(r.AttachmentURLs),
				RoundNumber:         r.RoundNumber,
				CreatedAt:           r.CreatedAt,
			})
		}
		resp.Revisions = items
	}

	return resp
}

// normalizeAttachmentURLs merges the legacy single URL with the new list,
// validates each is an https URL, dedupes, and caps at 5.
func normalizeAttachmentURLs(single string, many []string) ([]string, error) {
	out := make([]string, 0, len(many)+1)
	seen := make(map[string]struct{}, len(many)+1)
	add := func(raw string) error {
		u := strings.TrimSpace(raw)
		if u == "" {
			return nil
		}
		if !strings.HasPrefix(u, "https://") || len(u) > 2048 {
			return apperrors.ErrQMSInvalidAttachment
		}
		if _, dup := seen[u]; dup {
			return nil
		}
		seen[u] = struct{}{}
		out = append(out, u)
		return nil
	}
	if err := add(single); err != nil {
		return nil, err
	}
	for _, u := range many {
		if err := add(u); err != nil {
			return nil, err
		}
	}
	if len(out) > 5 {
		return nil, apperrors.ErrQMSInvalidAttachment
	}
	return out, nil
}

func encodeAttachmentURLs(urls []string) datatypes.JSON {
	if urls == nil {
		urls = []string{}
	}
	b, err := json.Marshal(urls)
	if err != nil {
		return datatypes.JSON([]byte("[]"))
	}
	return datatypes.JSON(b)
}

func decodeAttachmentURLs(raw datatypes.JSON) []string {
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

// ============================================================
// 11. SUBMIT ROADMAP (Freelancer)
// ============================================================
func (s *questMilestoneService) SubmitRoadmap(userID, questIDStr string, req questboarddto.SubmitRoadmapBody) (int64, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return 0, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return 0, apperrors.ErrQMSQuestNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return 0, apperrors.ErrQMSQuestNotFound
	}

	if quest.AssignedFreelancerID == nil || *quest.AssignedFreelancerID != userUUID {
		return 0, apperrors.ErrQMSNotAssignedFreelancer
	}
	if quest.Status != models.QuestStatusInProgress {
		return 0, apperrors.ErrQMSQuestNotInProgress
	}

	// Bulk update all 'draft' milestones to 'awaiting_client_review'
	count, err := s.milestoneRepo.BulkUpdateMilestoneStatus(
		questUUID,
		models.MilestoneStatusDraft,
		models.MilestoneStatusAwaitingClientReview,
		"",
		nil,
	)
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, errors.New("no draft milestones found to submit")
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneSentForReview,
		Title:       "Roadmap Submitted",
		Description: req.Note,
	})

	return count, nil
}

// ============================================================
// 12. APPROVE ROADMAP (Client)
// ============================================================
func (s *questMilestoneService) ApproveRoadmap(userID, questIDStr string, req questboarddto.ApproveRoadmapBody) (int64, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return 0, apperrors.ErrInvalidUserID
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return 0, apperrors.ErrQMSQuestNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return 0, apperrors.ErrQMSQuestNotFound
	}

	if quest.ClientID != userUUID {
		return 0, apperrors.ErrQMSNotQuestClient
	}
	if quest.Status != models.QuestStatusInProgress {
		return 0, apperrors.ErrQMSQuestNotInProgress
	}

	// Bulk update all 'awaiting_client_review' to 'agreed', stamping agreed_at.
	agreedAt := time.Now()
	count, err := s.milestoneRepo.BulkUpdateMilestoneStatus(
		questUUID,
		models.MilestoneStatusAwaitingClientReview,
		models.MilestoneStatusAgreed,
		"agreed_at",
		&agreedAt,
	)
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, errors.New("no milestones pending review")
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneAgreed,
		Title:       "Roadmap Approved",
		Description: req.Feedback,
	})

	return count, nil
}

// Silence unused import warning if needed
var _ = gorm.ErrRecordNotFound

// ============================================================
// PARTY COLLABORATION HELPERS
// ============================================================

// requireTeamLead resolves the quest and enforces that the caller is the
// assigned freelancer (team lead). Non-lead party members cannot author or
// negotiate milestones; they only get task and attachment rights.
func (s *questMilestoneService) requireTeamLead(questID, userID uuid.UUID) (*models.Quest, error) {
	quest, err := s.questRepo.FindByID(questID)
	if err != nil {
		return nil, apperrors.ErrQMSQuestNotFound
	}
	if quest.AssignedFreelancerID == nil || *quest.AssignedFreelancerID != userID {
		return nil, apperrors.ErrQMSNotAssignedFreelancer
	}
	return quest, nil
}

// resolveTaskAssignee defaults to the caller (the lead) and otherwise requires
// an active member of the quest's accepted party.
func (s *questMilestoneService) resolveTaskAssignee(quest *models.Quest, raw *string, callerID uuid.UUID) (*uuid.UUID, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		id := callerID
		return &id, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(*raw))
	if err != nil {
		return nil, apperrors.ErrQMSInvalidAssignee
	}
	if quest.AssignedFreelancerID != nil && *quest.AssignedFreelancerID == id {
		return &id, nil
	}
	if quest.AcceptedPartyID != nil && s.partyRepo != nil {
		member, err := s.partyRepo.FindMember(*quest.AcceptedPartyID, id)
		if err == nil && member.Status == models.MemberActive {
			return &id, nil
		}
	}
	return nil, apperrors.ErrQMSInvalidAssignee
}

// buildTaskPatchSet turns the additive task PATCH body into repository actions.
func (s *questMilestoneService) buildTaskPatchSet(
	quest *models.Quest,
	inputs []questboarddto.MilestoneTaskPatchInput,
	deleteIDs []string,
	callerID uuid.UUID,
) (questboardrepo.TaskPatchSet, error) {
	set := questboardrepo.TaskPatchSet{}

	for _, in := range inputs {
		if in.ID == nil || strings.TrimSpace(*in.ID) == "" {
			title := ""
			if in.Title != nil {
				title = strings.TrimSpace(*in.Title)
			}
			if len(title) < 2 {
				return set, apperrors.ErrQMSTitleRequired
			}
			assignee, err := s.resolveTaskAssignee(quest, in.AssigneeID, callerID)
			if err != nil {
				return set, err
			}
			task := models.Task{
				Title:      title,
				StartDate:  in.StartDate,
				EndDate:    in.EndDate,
				AssigneeID: assignee,
				Status:     models.TaskStatusToDo,
			}
			if in.Description != nil {
				task.Description = strings.TrimSpace(*in.Description)
			}
			if in.Status != nil {
				status := models.TaskStatus(*in.Status)
				if !isValidTaskStatus(status) {
					return set, apperrors.ErrQMSInvalidTaskStatus
				}
				task.Status = status
			}
			set.Create = append(set.Create, task)
			continue
		}

		taskID, err := uuid.Parse(strings.TrimSpace(*in.ID))
		if err != nil {
			return set, apperrors.ErrTaskNotFound
		}
		patch := questboardrepo.TaskPatch{
			ID:          taskID,
			Description: trimStringPtr(in.Description),
			StartDate:   in.StartDate,
			EndDate:     in.EndDate,
		}
		if in.Title != nil {
			title := strings.TrimSpace(*in.Title)
			if len(title) < 2 {
				return set, apperrors.ErrQMSTitleRequired
			}
			patch.Title = &title
		}
		if in.AssigneeID != nil {
			assignee, err := s.resolveTaskAssignee(quest, in.AssigneeID, callerID)
			if err != nil {
				return set, err
			}
			patch.AssigneeID = assignee
		}
		if in.Status != nil {
			status := models.TaskStatus(*in.Status)
			if !isValidTaskStatus(status) {
				return set, apperrors.ErrQMSInvalidTaskStatus
			}
			patch.Status = &status
		}
		set.Update = append(set.Update, patch)
	}

	for _, raw := range deleteIDs {
		id, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			return set, apperrors.ErrTaskNotFound
		}
		set.DeleteIDs = append(set.DeleteIDs, id)
	}

	return set, nil
}

func trimStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	return &s
}

func isValidTaskStatus(status models.TaskStatus) bool {
	switch status {
	case models.TaskStatusToDo, models.TaskStatusInProgress, models.TaskStatusCompleted:
		return true
	}
	return false
}
