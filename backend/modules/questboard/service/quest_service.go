package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	authrepo "techguild-backend/modules/auth/repository"
	partyrepo "techguild-backend/modules/party/repository"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentssvc "techguild-backend/modules/payments/service"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardrepo "techguild-backend/modules/questboard/repository"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"techguild-backend/models"
	"techguild-backend/utils"
)

var ()

type QuestService interface {
	CreateQuestDraft(userID string, req questboarddto.CreateQuestBody) (*questboarddto.CreateQuestResponse, error)
	PublishQuest(userID string, questID string, req questboarddto.PublishQuestBody) (*questboarddto.PublishQuestResponse, error)
	ListQuests(userID string, req questboarddto.ListQuestsInput) (*questboarddto.ListQuestsResponse, error)
	GetQuestDetails(userID string, questID string) (*questboarddto.QuestDetailsResponse, error)
	RejectQuest(userID string, questID string, req questboarddto.RejectQuestBody) (*questboarddto.RejectQuestResponse, error)
	UpdateQuest(userID string, questID string, req questboarddto.UpdateQuestBody) (*questboarddto.UpdateQuestResponse, error)
	SaveQuest(userID string, questID string) (*questboarddto.SaveQuestResponse, error)
	ListSavedQuests(userID string, page, limit int) (*questboarddto.ListSavedQuestsResponse, error)
	GetBoardSummary(userID string) (*questboarddto.QuestBoardSummaryResponse, error)
	DeleteQuest(userID string, questID string) (*questboarddto.DeleteQuestResponse, error)
	GetClientSummary(userID string) (*questboarddto.ClientQuestSummaryResponse, error)
	ListQuestActivity(userID string, req questboarddto.ListQuestActivityInput) (*questboarddto.ListQuestActivityResponse, error)
	GetQuestActivity(userID string, questID string, req questboarddto.GetQuestActivityInput) (*questboarddto.QuestActivityResponse, error)
}

type questService struct {
	questRepo     questboardrepo.QuestRepository
	userRepo      authrepo.UserRepository
	partyRepo     *partyrepo.PartyRepository
	milestoneRepo questboardrepo.QuestMilestoneRepository
	appRepo       questboardrepo.QuestApplicationRepository
	refundSvc     *paymentssvc.RefundService
}

func NewQuestService() QuestService {
	return &questService{
		questRepo:     questboardrepo.NewQuestRepository(),
		userRepo:      authrepo.NewUserRepository(),
		partyRepo:     partyrepo.NewPartyRepository(),
		milestoneRepo: questboardrepo.NewQuestMilestoneRepository(),
		appRepo:       questboardrepo.NewQuestApplicationRepository(),
	}
}

// NewQuestServiceWithRefund wires refunds into RejectQuest (cancel-with-refund).
// Constructors without a paymentssvc.RefundService still cancel, but refuse to guess when a
// refundable milestone exists.
func NewQuestServiceWithRefund(refundSvc *paymentssvc.RefundService) QuestService {
	svc := NewQuestService().(*questService)
	svc.refundSvc = refundSvc
	return svc
}

func NewQuestServiceWithRepos(
	questRepo questboardrepo.QuestRepository,
	userRepo authrepo.UserRepository,
	partyRepo *partyrepo.PartyRepository,
) QuestService {
	return &questService{
		questRepo:     questRepo,
		userRepo:      userRepo,
		partyRepo:     partyRepo,
		milestoneRepo: questboardrepo.NewQuestMilestoneRepository(),
		appRepo:       questboardrepo.NewQuestApplicationRepository(),
	}
}

// ============================================================
// 1. CreateQuestDraft — creates a draft quest (NO milestones)
// ============================================================
// Freelancer will create milestones AFTER being accepted via the
// application flow. Quest has NO milestones at creation time.
func (s *questService) CreateQuestDraft(userID string, req questboarddto.CreateQuestBody) (*questboarddto.CreateQuestResponse, error) {
	clientUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil || user == nil {
		return nil, apperrors.ErrUserNotFound
	}

	if user.AccountType == nil {
		return nil, apperrors.ErrOnlyClientAllowed
	}

	accType := string(*user.AccountType)
	if accType != string(models.AccountTypeClientAdmin) &&
		accType != string(models.AccountTypeClient) &&
		accType != string(models.AccountTypeClientOwner) &&
		accType != string(models.AccountTypeClientMember) {
		return nil, apperrors.ErrOnlyClientAllowed
	}

	isVerified := false
	if user.Status == models.StatusActive {
		isVerified = true
	} else {
		vRecord, err := s.userRepo.GetVerificationRecordByUserID(userID)
		if err == nil && vRecord != nil && vRecord.Status == models.VerificationApproved {
			isVerified = true
		}
	}
	if !isVerified {
		return nil, apperrors.ErrClientNotVerified
	}

	title := strings.TrimSpace(req.Title)
	if len(title) < 3 || len(title) > 100 {
		return nil, errors.New("quest title must be between 3 and 100 characters")
	}

	description := strings.TrimSpace(req.Description)
	if len(description) < 10 {
		return nil, errors.New("quest description must be at least 10 characters")
	}

	category := strings.TrimSpace(req.Category)
	if category == "" {
		return nil, errors.New("quest category is required")
	}

	if req.BudgetMinor < 100000 {
		return nil, errors.New("quest budget must be at least ₹1,000 (100000 paise)")
	}

	if req.TimelineDays < 1 {
		return nil, errors.New("quest timeline must be at least 1 day")
	}

	if len(req.Skills) == 0 {
		return nil, errors.New("at least one technical skill is required")
	}

	// Budget is reference-only at draft time
	budgetRupees := float64(req.BudgetMinor) / 100.0

	clientRank := user.Rank
	if clientRank == "" {
		clientRank = models.RankF
	}
	if err := utils.ValidateBudgetForRank(clientRank, budgetRupees); err != nil {
		return nil, err
	}

	requiredMinRank, err := utils.ComputeRequiredMinRank(budgetRupees)
	if err != nil {
		return nil, err
	}

	complexity := models.QuestComplexity(req.Complexity)
	if complexity == "" {
		complexity = models.QuestComplexityIntermediate
	}

	questType := models.QuestType(req.QuestType)
	if questType == "" {
		questType = models.QuestTypeStandard
	}

	quest := &models.Quest{
		ClientID:        clientUUID,
		Title:           title,
		Description:     description,
		Category:        category,
		Industry:        strings.TrimSpace(req.Industry),
		Complexity:      complexity,
		BudgetMinor:     req.BudgetMinor,
		TimelineDays:    req.TimelineDays,
		QuestType:       questType,
		RequiredMinRank: requiredMinRank,
		ExperienceLevel: strings.TrimSpace(req.ExperienceLevel),
		SoftSkills:      pq.StringArray(req.SoftSkills),
		Status:          models.QuestStatusDraft,
	}

	if len(req.Languages) > 0 {
		langBytes, err := json.Marshal(req.Languages)
		if err == nil {
			quest.Languages = datatypes.JSON(langBytes)
		}
	}

	// Build Skills
	skills := make([]models.QuestSkill, len(req.Skills))
	for i, s := range req.Skills {
		prof := strings.TrimSpace(s.ProficiencyLevel)
		if prof == "" {
			prof = "intermediate"
		}
		skills[i] = models.QuestSkill{
			Name:             strings.TrimSpace(s.Name),
			ProficiencyLevel: prof,
			IsCore:           s.IsCore,
		}
	}

	// Milestones are NOT created here.
	// Freelancer creates them AFTER being accepted via the application flow.
	if err := s.questRepo.CreateQuestWithSkills(quest, skills); err != nil {
		return nil, fmt.Errorf("failed to save quest draft: %w", err)
	}

	return &questboarddto.CreateQuestResponse{
		QuestID:         quest.ID.String(),
		Title:           quest.Title,
		Status:          string(quest.Status),
		BudgetMinor:     quest.BudgetMinor,
		RequiredMinRank: quest.RequiredMinRank,
		CreatedAt:       quest.CreatedAt,
	}, nil
}

// ============================================================
// 2. PublishQuest — draft → open (escrow deposit)
// ============================================================
func (s *questService) PublishQuest(userID string, questID string, req questboarddto.PublishQuestBody) (*questboarddto.PublishQuestResponse, error) {
	clientUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}

	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}

	if quest.ClientID != clientUUID {
		return nil, errors.New("only the client owner can publish this quest")
	}

	if quest.Status != models.QuestStatusDraft {
		return nil, apperrors.ErrQuestNotDraft
	}

	// Publishing has no payment prerequisite: escrow is funded per-milestone by
	// MilestoneFundingService.FundMilestone once a milestone reaches `agreed`.
	now := time.Now()
	quest.Status = models.QuestStatusOpen
	quest.PublishedAt = &now

	if err := s.questRepo.UpdateQuest(quest); err != nil {
		return nil, fmt.Errorf("failed to publish quest: %w", err)
	}

	meta, _ := json.Marshal(map[string]interface{}{
		"budget_minor":      quest.BudgetMinor,
		"required_min_rank": quest.RequiredMinRank,
		"published_at":      now,
	})
	_ = s.questRepo.CreateAuditLog(&models.AuditLog{
		UserID:   &clientUUID,
		Action:   "quest_published",
		Entity:   "quest",
		EntityID: quest.ID.String(),
		Metadata: datatypes.JSON(meta),
	})
	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     quest.ID,
		ActorID:     clientUUID,
		ActionType:  models.ActivityQuestPublished,
		Title:       "Quest published",
		Description: quest.Title,
	})

	return &questboarddto.PublishQuestResponse{
		QuestID:        quest.ID.String(),
		Title:          quest.Title,
		Status:         string(quest.Status),
		PublishedAt:    now,
		IsEscrowFunded: quest.IsEscrowFunded,
		Message:        "Quest published successfully and open for applications",
	}, nil
}

// ============================================================
// 3. ListQuests — tier-locked asymmetric visibility
// ============================================================
func (s *questService) ListQuests(userID string, req questboarddto.ListQuestsInput) (*questboarddto.ListQuestsResponse, error) {
	requesterRank := models.RankF

	var user *models.User
	if userID != "" {
		if u, err := s.userRepo.GetUserByID(userID); err == nil && u != nil {
			user = u
			if u.Rank != "" {
				requesterRank = u.Rank
			}
		}
	}

	var minBudgetPtr, maxBudgetPtr *float64
	if req.MinBudget > 0 {
		minBudgetPtr = &req.MinBudget
	}
	if req.MaxBudget > 0 {
		maxBudgetPtr = &req.MaxBudget
	}

	tlMin, tlMax := timelineBounds(req.TimelineBucket)

	filter := questboardrepo.QuestFilter{
		Category:    req.Category,
		Complexity:  req.Complexity,
		MinBudget:   minBudgetPtr,
		MaxBudget:   maxBudgetPtr,
		Search:      strings.TrimSpace(req.Search),
		QuestType:   strings.TrimSpace(req.QuestType),
		Skills:      splitCSV(req.Skills),
		ClientRank:  strings.TrimSpace(req.ClientRank),
		TimelineMin: tlMin,
		TimelineMax: tlMax,
		Sort:        req.Sort,
		Cursor:      req.Cursor,
		Limit:       req.Limit,
	}

	// Three audiences:
	//   admin      → all quests, no client scoping (explicit filters still apply)
	//   client     → own quests only, all statuses
	//   freelancer → rank-filtered marketplace, open/published by default
	// mine=true scopes any authenticated caller to quests they own.
	accountType := ""
	if user != nil && user.AccountType != nil {
		accountType = string(*user.AccountType)
	}

	switch {
	case req.Mine:
		if user == nil {
			return &questboarddto.ListQuestsResponse{
				Quests:     []questboarddto.QuestListItem{},
				NextCursor: "",
				HasMore:    false,
				Total:      0,
			}, nil
		}
		ownerUUID := user.ID
		filter.ClientID = &ownerUUID
		if req.Status != "" {
			filter.Status = req.Status
		}
	case accountType == string(models.AccountTypeAdmin):
		if req.Status != "" {
			filter.Status = req.Status
		}
	case strings.HasPrefix(accountType, "client"):
		clientUUID := user.ID
		filter.ClientID = &clientUUID
		if req.Status != "" {
			filter.Status = req.Status
		}
	default:
		// Freelancer marketplace view; also covers anonymous / account-type-less callers.
		filter.AllowedRanks = utils.GetVisibleRanks(requesterRank)
		if req.Status != "" {
			// SEC-003 item 6: non-owners only ever reach public statuses. A
			// non-public filter (draft, in_progress, cancelled, …) matches
			// nothing — it must neither leak other users' drafts nor silently
			// widen to the whole marketplace.
			if !isPublicMarketplaceStatus(req.Status) {
				return &questboarddto.ListQuestsResponse{
					Quests:     []questboarddto.QuestListItem{},
					NextCursor: "",
					HasMore:    false,
					Total:      0,
				}, nil
			}
			filter.Status = req.Status
		} else {
			filter.StatusIn = publicMarketplaceStatuses()
		}
	}

	quests, nextCursor, hasMore, total, err := s.questRepo.ListQuests(filter)
	if err != nil {
		return nil, fmt.Errorf("failed to query quests: %w", err)
	}

	ids := questIDs(quests)
	applicantCounts, err := s.questRepo.CountApplicantsByQuestIDs(ids)
	if err != nil {
		applicantCounts = map[uuid.UUID]int64{}
	}
	savedIDs, userSkills := s.viewerState(user, ids)
	reputations := s.clientReputations(quests)

	items := make([]questboarddto.QuestListItem, len(quests))
	for i, q := range quests {
		items[i] = s.questListItem(q, userSkills, savedIDs, applicantCounts, reputations)
	}

	return &questboarddto.ListQuestsResponse{
		Quests:     items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
		Total:      int(total),
	}, nil
}

// ============================================================
// 4. GetQuestDetails — FULL FIX for visibility bug
// ============================================================
// Previous bug: AcceptedPartyID != nil condition meant direct-flow
// (individual) accepted quests were NOT visible to the assigned freelancer.
//
// Fix:
//   - Owner/Admin → always visible
//   - Open/Published → rank sufficient → visible
//   - InProgress/Completed/Cancelled → visible to:
//   - assigned freelancer (AssignedFreelancerID == requester)
//   - active party member (if AcceptedPartyID != nil)
//   - Anything else → 403
func (s *questService) GetQuestDetails(userID string, questID string) (*questboarddto.QuestDetailsResponse, error) {
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}

	var requesterUUID uuid.UUID
	var user *models.User
	requesterRank := models.RankF

	if userID != "" {
		if uUUID, err := uuid.Parse(userID); err == nil {
			requesterUUID = uUUID
		}
		if u, err := s.userRepo.GetUserByID(userID); err == nil && u != nil {
			user = u
			if u.Rank != "" {
				requesterRank = u.Rank
			}
		}
	}

	isOwner := quest.ClientID == requesterUUID
	isAdmin := user != nil && user.AccountType != nil &&
		string(*user.AccountType) == string(models.AccountTypeAdmin)

	if !isOwner && !isAdmin {
		isOpenish := quest.Status == models.QuestStatusOpen ||
			quest.Status == models.QuestStatusPublished

		if isOpenish {
			// Marketplace visibility — rank gate
			if !utils.IsRankSufficient(requesterRank, quest.RequiredMinRank) {
				return nil, fmt.Errorf(
					"quest requires rank %s which is higher than your rank %s",
					quest.RequiredMinRank, requesterRank,
				)
			}
		} else if quest.Status == models.QuestStatusInProgress ||
			quest.Status == models.QuestStatusCompleted ||
			quest.Status == models.QuestStatusCancelled {

			// Post-acceptance visibility — only assigned entities can see
			isAssigned := quest.AssignedFreelancerID != nil &&
				*quest.AssignedFreelancerID == requesterUUID

			isMember := false
			if quest.AcceptedPartyID != nil {
				if members, err := s.partyRepo.GetMembers(*quest.AcceptedPartyID); err == nil {
					for _, m := range members {
						if m.UserID == requesterUUID && m.Status == models.MemberActive {
							isMember = true
							break
						}
					}
				}
			}

			if !isAssigned && !isMember {
				return nil, apperrors.ErrQuestNotVisible
			}
		} else {
			// Draft or unknown status — only owner/admin (already handled above)
			return nil, apperrors.ErrQuestNotVisible
		}
	}

	// --- Build response ---

	if !isOwner {
		if err := s.questRepo.IncrementQuestViews(quest.ID); err == nil {
			quest.ViewsCount++
		}
	}

	applicantCounts, err := s.questRepo.CountApplicantsByQuestIDs([]uuid.UUID{quest.ID})
	if err != nil {
		applicantCounts = map[uuid.UUID]int64{}
	}
	savedIDs, userSkills := s.viewerState(user, []uuid.UUID{quest.ID})
	var questProcess *questboarddto.QuestProcessResponse
	if requesterUUID != uuid.Nil && !isOwner {
		if app, _ := s.appRepo.FindByQuestAndFreelancer(quest.ID, requesterUUID); app != nil {
			questProcess = loadQuestProcess(s.questRepo, quest.ID, app)
		}
	}

	milestones := make([]questboarddto.QuestDetailMilestone, len(quest.Milestones))
	for i, m := range quest.Milestones {
		milestones[i] = questboarddto.QuestDetailMilestone{
			ID:          m.ID.String(),
			Title:       m.Title,
			Description: m.Description,
			Amount:      utils.PaiseToRupees(m.AmountMinor),
			DueDays:     m.DueDays,
			OrderIndex:  m.OrderIndex,
			Status:      string(m.Status),
		}
	}

	skills := make([]questboarddto.QuestDetailSkill, len(quest.Skills))
	for i, sk := range quest.Skills {
		skills[i] = questboarddto.QuestDetailSkill{
			ID:               sk.ID.String(),
			Name:             sk.Name,
			ProficiencyLevel: sk.ProficiencyLevel,
			IsCore:           sk.IsCore,
		}
	}

	clientName := "Anonymous Client"
	if quest.Client.FirstName != "" {
		clientName = strings.TrimSpace(quest.Client.FirstName + " " + quest.Client.LastName)
	}

	var acceptedPartyIDStr *string
	if quest.AcceptedPartyID != nil {
		s := quest.AcceptedPartyID.String()
		acceptedPartyIDStr = &s
	}

	var chatChannelID *string
	if channelID, err := s.questRepo.FindChatChannelIDByQuestID(quest.ID); err == nil && channelID != nil {
		value := channelID.String()
		chatChannelID = &value
	}

	reputations := s.clientReputations([]models.Quest{*quest})
	rep := reputations[quest.ClientID]
	var memberSince *time.Time
	if !rep.MemberSince.IsZero() {
		value := rep.MemberSince
		memberSince = &value
	}

	return &questboarddto.QuestDetailsResponse{
		ID:                    quest.ID.String(),
		ClientID:              quest.ClientID.String(),
		ClientName:            clientName,
		ClientRank:            quest.Client.Rank,
		ClientRating:          rep.Rating,
		ClientReviewsCount:    rep.ReviewsCount,
		ClientQuestsPosted:    rep.QuestsPosted,
		ClientTotalQuests:     rep.QuestsPosted,
		ClientCompletedQuests: rep.QuestsCompleted,
		ClientQuestsCompleted: rep.QuestsCompleted,
		ClientTotalSpentINR:   utils.PaiseToRupees(rep.TotalSpentMinor),
		ClientTotalSpent:      utils.PaiseToRupees(rep.TotalSpentMinor),
		ClientVerified:        rep.Verified,
		ClientMemberSince:     memberSince,
		Title:                 quest.Title,
		Description:           quest.Description,
		Category:              quest.Category,
		Industry:              quest.Industry,
		Complexity:            string(quest.Complexity),
		BudgetINR:             utils.PaiseToRupees(quest.BudgetMinor),
		TimelineDays:          quest.TimelineDays,
		QuestType:             string(quest.QuestType),
		RequiredMinRank:       quest.RequiredMinRank,
		ExperienceLevel:       quest.ExperienceLevel,
		SoftSkills:            []string(quest.SoftSkills),
		Status:                string(quest.Status),
		PublishedAt:           quest.PublishedAt,
		IsEscrowFunded:        quest.IsEscrowFunded,
		AcceptedPartyID:       acceptedPartyIDStr,
		ChatChannelID:         chatChannelID,
		Milestones:            milestones,
		Skills:                skills,
		ApplicantsCount:       int(applicantCounts[quest.ID]),
		ViewsCount:            quest.ViewsCount,
		IsSaved:               savedIDs[quest.ID],
		MatchPercentage:       matchPercentage(skillNamesOf(quest.Skills), userSkills),
		QuestProcess:          questProcess,
		CreatedAt:             quest.CreatedAt,
		UpdatedAt:             quest.UpdatedAt,
	}, nil
}

// ============================================================
// 5. RejectQuest — client cancels/rejects (refunds held escrow)
// ============================================================
// Allowed on: open, published, in_progress
// Not allowed on: cancelled, completed
// Captured milestones (work_in_progress, submitted_for_release, funded) are
// refunded through paymentssvc.RefundService; a funding_pending milestone holds
// no captured money, so its checkout intent is voided instead. The quest only
// becomes cancelled once no captured escrow is left held — if a refund fails,
// the quest stays in its current (recoverable) state and the cancel can be
// retried, replaying the idempotent refunds.
func (s *questService) RejectQuest(userID string, questID string, req questboarddto.RejectQuestBody) (*questboarddto.RejectQuestResponse, error) {
	clientUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}

	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}

	if quest.ClientID != clientUUID {
		return nil, apperrors.ErrOnlyClientCanCancel
	}

	if quest.Status == models.QuestStatusCancelled ||
		quest.Status == models.QuestStatusCompleted {
		return nil, apperrors.ErrQuestAlreadyFinished
	}

	// Legacy quest-level escrow has no per-milestone rows to walk; cancelling
	// would strand the deposit, so hand it to manual reconciliation instead.
	if quest.IsEscrowFunded {
		return nil, apperrors.ErrQuestLegacyEscrow
	}

	reason := strings.TrimSpace(req.Reason)
	if len(reason) < 5 {
		reason = "Quest cancelled by client"
	}

	// Refund sequentially, oldest milestone first. Keys are deterministic per
	// milestone, so a retried cancel replays the existing refund instead of
	// refunding twice.
	milestones, err := s.milestoneRepo.FindByQuestID(qUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to load milestones: %w", err)
	}

	var refundedMinor int64
	var refundedCount int
	var cancelledPendingCount int
	for i := range milestones {
		m := &milestones[i]
		switch m.Status {
		case models.MilestoneStatusWorkInProgress,
			models.MilestoneStatusSubmittedForRelease,
			models.MilestoneStatusFunded:
			if s.refundSvc == nil {
				return nil, errors.New("refund service is not configured")
			}
			res, err := s.refundSvc.RequestRefund(userID, questID, m.ID.String(), paymentsdto.RequestRefundBody{
				Reason:         reason,
				IdempotencyKey: fmt.Sprintf("quest:%s:cancel:%s", questID, m.ID),
			})
			if err != nil {
				if skippableCancelRefundError(err) {
					continue
				}
				return nil, fmt.Errorf("refund failed for milestone %s: %w", m.ID, err)
			}
			refundedCount++
			refundedMinor += res.RefundAmountMinor

		case models.MilestoneStatusFundingPending:
			// QUEST-102: the async checkout never captured money, so there is
			// nothing to refund — void the pending funding intent only.
			if err := s.cancelPendingFundingIntent(m); err != nil {
				return nil, fmt.Errorf("cancel pending funding for milestone %s: %w", m.ID, err)
			}
			cancelledPendingCount++

		default:
			continue
		}
	}

	// QUEST-102: never cancel the quest while captured escrow is still held.
	// Anything that still holds escrow here is money we did not give back (a
	// refund that could not start, a disputed milestone, ...). Abort and leave
	// the quest in its current state; refunds are idempotent, so a retry picks
	// up where this attempt stopped instead of stranding funds.
	var strandedEscrow int64
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_id = ? AND status = ?", quest.ID, models.EscrowStatusHeld).
		Count(&strandedEscrow).Error; err != nil {
		return nil, fmt.Errorf("verify escrow refunds: %w", err)
	}
	if strandedEscrow > 0 {
		return nil, apperrors.ErrQuestCancelEscrowStranded
	}

	quest.Status = models.QuestStatusCancelled
	if err := s.questRepo.UpdateQuest(quest); err != nil {
		return nil, fmt.Errorf("failed to cancel quest: %w", err)
	}

	meta, _ := json.Marshal(map[string]interface{}{
		"reason": req.Reason,
	})
	_ = s.questRepo.CreateAuditLog(&models.AuditLog{
		UserID:   &clientUUID,
		Action:   "quest_cancelled",
		Entity:   "quest",
		EntityID: quest.ID.String(),
		Metadata: datatypes.JSON(meta),
	})
	closeTemporaryChatsForQuest(quest.ID)
	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     quest.ID,
		ActorID:     clientUUID,
		ActionType:  models.ActivityQuestCancelled,
		Title:       "Quest cancelled",
		Description: reason,
	})

	message := "Quest has been cancelled successfully"
	switch {
	case refundedCount > 0 && cancelledPendingCount > 0:
		message = fmt.Sprintf("Quest cancelled: %d milestone refund(s) initiated and %d pending funding(s) cancelled",
			refundedCount, cancelledPendingCount)
	case refundedCount > 0:
		message = fmt.Sprintf("Quest cancelled and %d milestone refund(s) initiated", refundedCount)
	case cancelledPendingCount > 0:
		message = fmt.Sprintf("Quest cancelled and %d pending funding(s) cancelled", cancelledPendingCount)
	}

	return &questboarddto.RejectQuestResponse{
		QuestID:            quest.ID.String(),
		Status:             string(quest.Status),
		EscrowRefunded:     refundedCount > 0,
		EscrowRefundAmount: utils.PaiseToRupees(refundedMinor),
		Message:            message,
	}, nil
}

// cancelPendingFundingIntent voids a funding_pending milestone's checkout. The
// async order was created but no money moved (payment, escrow and milestone
// payment are all still pending), so there is nothing to refund — only the
// local intent to cancel. Every write is conditional on the row still being
// pending, so a capture that landed in the meantime leaves a now-funded,
// escrow-held milestone and this returns ErrQuestCancelFundingRace: the caller
// re-runs and refunds it instead of cancelling under a held escrow.
func (s *questService) cancelPendingFundingIntent(m *models.QuestMilestone) error {
	return postgres.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.QuestMilestone{}).
			Where("id = ? AND status = ?", m.ID, models.MilestoneStatusFundingPending).
			Update("status", models.MilestoneStatusCancelled)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return apperrors.ErrQuestCancelFundingRace
		}

		if err := tx.Model(&models.MilestonePayment{}).
			Where("quest_milestone_id = ? AND status = ?", m.ID, models.MilestonePaymentPending).
			Update("status", models.MilestonePaymentFailed).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.EscrowTransaction{}).
			Where("quest_milestone_id = ? AND status = ?", m.ID, models.EscrowStatusPending).
			Update("status", models.EscrowStatusFailed).Error; err != nil {
			return err
		}
		// Cancelling the payment is what rejects a late capture or the
		// reconciliation job: MarkPaymentCaptured only proceeds from
		// pending/failed, so a captured webhook after this is a no-op.
		return tx.Model(&models.Payment{}).
			Where("quest_milestone_id = ? AND status = ?", m.ID, models.PaymentStatusPending).
			Update("status", models.PaymentStatusCancelled).Error
	})
}

// skippableCancelRefundError reports refund failures that mean "this milestone
// has nothing to refund during a bulk cancel": a refund already in flight or
// done, escrow never held (e.g. only failed funding attempts), or the milestone
// left a refundable state concurrently.
func skippableCancelRefundError(err error) bool {
	return errors.Is(err, apperrors.ErrRefStateRace) ||
		errors.Is(err, apperrors.ErrRefAlreadyRefunded) ||
		errors.Is(err, apperrors.ErrRefInvalidState) ||
		errors.Is(err, apperrors.ErrRefEscrowNotFound) ||
		errors.Is(err, apperrors.ErrRefPaymentNotFound) ||
		errors.Is(err, apperrors.ErrRefEscrowNotHeld)
}

// ============================================================
// 6. UpdateQuest — partial edit of a draft quest (owner only)
// ============================================================
func (s *questService) UpdateQuest(userID string, questID string, req questboarddto.UpdateQuestBody) (*questboarddto.UpdateQuestResponse, error) {
	clientUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}
	if quest.ClientID != clientUUID {
		return nil, apperrors.ErrQuestNotOwner
	}
	if quest.Status != models.QuestStatusDraft {
		return nil, apperrors.ErrQuestNotEditable
	}

	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if len(title) < 3 || len(title) > 100 {
			return nil, errors.New("quest title must be between 3 and 100 characters")
		}
		quest.Title = title
	}
	if req.Description != nil {
		description := strings.TrimSpace(*req.Description)
		if len(description) < 10 {
			return nil, errors.New("quest description must be at least 10 characters")
		}
		quest.Description = description
	}
	if req.Category != nil {
		category := strings.TrimSpace(*req.Category)
		if category == "" {
			return nil, errors.New("quest category is required")
		}
		quest.Category = category
	}
	if req.Industry != nil {
		quest.Industry = strings.TrimSpace(*req.Industry)
	}
	if req.Complexity != nil {
		if v := strings.TrimSpace(*req.Complexity); v != "" {
			quest.Complexity = models.QuestComplexity(v)
		}
	}
	if req.BudgetMinor != nil {
		if *req.BudgetMinor < 100000 {
			return nil, errors.New("quest budget must be at least ₹1,000 (100000 paise)")
		}
		quest.BudgetMinor = *req.BudgetMinor
	}
	if req.TimelineDays != nil {
		if *req.TimelineDays < 1 {
			return nil, errors.New("quest timeline must be at least 1 day")
		}
		quest.TimelineDays = *req.TimelineDays
	}
	if req.QuestType != nil {
		if v := strings.TrimSpace(*req.QuestType); v != "" {
			quest.QuestType = models.QuestType(v)
		}
	}
	if req.ExperienceLevel != nil {
		quest.ExperienceLevel = strings.TrimSpace(*req.ExperienceLevel)
	}
	if req.SoftSkills != nil {
		quest.SoftSkills = pq.StringArray(*req.SoftSkills)
	}
	if req.Languages != nil {
		if langBytes, err := json.Marshal(*req.Languages); err == nil {
			quest.Languages = datatypes.JSON(langBytes)
		}
	}

	// A budget change moves the marketplace rank gate with it.
	budgetRupees := float64(quest.BudgetMinor) / 100.0
	clientRank := quest.Client.Rank
	if clientRank == "" {
		clientRank = models.RankF
	}
	if err := utils.ValidateBudgetForRank(clientRank, budgetRupees); err != nil {
		return nil, err
	}
	requiredMinRank, err := utils.ComputeRequiredMinRank(budgetRupees)
	if err != nil {
		return nil, err
	}
	quest.RequiredMinRank = requiredMinRank

	replaceSkills := req.Skills != nil
	skills := make([]models.QuestSkill, 0)
	if replaceSkills {
		if len(*req.Skills) == 0 {
			return nil, errors.New("at least one technical skill is required")
		}
		for _, sk := range *req.Skills {
			prof := strings.TrimSpace(sk.ProficiencyLevel)
			if prof == "" {
				prof = "intermediate"
			}
			skills = append(skills, models.QuestSkill{
				Name:             strings.TrimSpace(sk.Name),
				ProficiencyLevel: prof,
				IsCore:           sk.IsCore,
			})
		}
	}

	if err := s.questRepo.UpdateDraftQuest(quest, skills, replaceSkills); err != nil {
		return nil, fmt.Errorf("failed to update quest draft: %w", err)
	}
	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     quest.ID,
		ActorID:     clientUUID,
		ActionType:  models.ActivityQuestUpdated,
		Title:       "Quest draft updated",
		Description: quest.Title,
	})

	return &questboarddto.UpdateQuestResponse{
		QuestID:         quest.ID.String(),
		Title:           quest.Title,
		Status:          string(quest.Status),
		BudgetMinor:     quest.BudgetMinor,
		RequiredMinRank: quest.RequiredMinRank,
		UpdatedAt:       quest.UpdatedAt,
	}, nil
}

// ============================================================
// 7. SaveQuest — toggle a bookmark
// ============================================================
func (s *questService) SaveQuest(userID string, questID string) (*questboarddto.SaveQuestResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}

	saved, err := s.questRepo.ToggleSavedQuest(userUUID, qUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to toggle saved quest: %w", err)
	}

	if saved {
		// Best-effort feed entry; a bookmark must not fail because of it.
		_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
			QuestID:     qUUID,
			ActorID:     userUUID,
			ActionType:  models.ActivityQuestSaved,
			Title:       "Quest saved",
			Description: quest.Title,
		})
	}

	return &questboarddto.SaveQuestResponse{QuestID: qUUID.String(), Saved: saved}, nil
}

// ============================================================
// 8. ListSavedQuests — the caller's bookmarks
// ============================================================
func (s *questService) ListSavedQuests(userID string, page, limit int) (*questboarddto.ListSavedQuestsResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}

	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	offset := (page - 1) * limit

	quests, total, err := s.questRepo.ListSavedQuestsPaginated(userUUID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list saved quests: %w", err)
	}

	ids := questIDs(quests)
	applicantCounts, err := s.questRepo.CountApplicantsByQuestIDs(ids)
	if err != nil {
		applicantCounts = map[uuid.UUID]int64{}
	}
	savedIDs := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		savedIDs[id] = true
	}

	userSkills := map[string]bool{}
	if names, err := s.questRepo.GetUserSkillNames(userUUID); err == nil {
		userSkills = lowerSkillSet(names)
	}
	reputations := s.clientReputations(quests)

	items := make([]questboarddto.QuestListItem, len(quests))
	for i, q := range quests {
		items[i] = s.questListItem(q, userSkills, savedIDs, applicantCounts, reputations)
	}

	return &questboarddto.ListSavedQuestsResponse{
		Quests: items,
		Total:  int(total),
		Page:   page,
		Limit:  limit,
	}, nil
}

// ============================================================
// 9. GetBoardSummary — freelancer quest-board KPIs
// ============================================================
func (s *questService) GetBoardSummary(userID string) (*questboarddto.QuestBoardSummaryResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil || user == nil {
		return nil, apperrors.ErrUserNotFound
	}

	statusCounts, err := s.appRepo.CountByStatusForFreelancer(userUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to count applications: %w", err)
	}
	var applied int64
	for _, count := range statusCounts {
		applied += count
	}

	activeQuests, err := s.questRepo.ListQuestsForPartyViewer(userUUID, string(models.QuestStatusInProgress))
	if err != nil {
		return nil, fmt.Errorf("failed to list active quests: %w", err)
	}

	recent, err := s.appRepo.ListRecentByFreelancer(userUUID, 5)
	if err != nil {
		return nil, fmt.Errorf("failed to list recent applications: %w", err)
	}
	recentItems := make([]questboarddto.QuestBoardApplicationItem, 0, len(recent))
	for _, app := range recent {
		clientName := strings.TrimSpace(app.Quest.Client.FirstName + " " + app.Quest.Client.LastName)
		highlighted := []string(app.HighlightedSkills)
		if highlighted == nil {
			highlighted = []string{}
		}
		paymentType := string(app.PaymentType)
		if paymentType == "" {
			paymentType = string(models.PaymentTypeMilestoneWise)
		}
		recentItems = append(recentItems, questboarddto.QuestBoardApplicationItem{
			ApplicationID:     app.ID.String(),
			QuestID:           app.QuestID.String(),
			QuestTitle:        app.Quest.Title,
			QuestCategory:     app.Quest.Category,
			QuestType:         string(app.Quest.QuestType),
			QuestStatus:       string(app.Quest.Status),
			ClientName:        clientName,
			BudgetINR:         utils.PaiseToRupees(app.Quest.BudgetMinor),
			QuestBudgetINR:    utils.PaiseToRupees(app.Quest.BudgetMinor),
			ProposedBudgetINR: utils.PaiseToRupees(app.ProposedBudget),
			EstimatedDuration: app.EstimatedDuration,
			HighlightedSkills: highlighted,
			PaymentType:       paymentType,
			AdvancePercentage: app.AdvancePercentage,
			Availability:      applicationAvailabilityLabel(app.Availability),
			Status:            string(app.Status),
			SubmittedAt:       applicationSubmittedAt(&app),
			ViewedAt:          app.ViewedAt,
			ShortlistedAt:     app.ShortlistedAt,
			AcceptedAt:        app.AcceptedAt,
			RejectedAt:        app.RejectedAt,
			WithdrawnAt:       app.WithdrawnAt,
			RejectReason:      app.RejectReason,
			NextStep:          applicationNextStep(&app),
			AppliedAt:         app.CreatedAt,
			UpdatedAt:         app.UpdatedAt,
		})
	}

	rank := user.Rank
	if rank == "" {
		rank = models.RankF
	}
	candidates, _, _, _, err := s.questRepo.ListQuests(questboardrepo.QuestFilter{
		AllowedRanks: utils.GetVisibleRanks(rank),
		Status:       string(models.QuestStatusOpen),
		Limit:        50,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to load recommended quests: %w", err)
	}

	ids := questIDs(candidates)
	applicantCounts, err := s.questRepo.CountApplicantsByQuestIDs(ids)
	if err != nil {
		applicantCounts = map[uuid.UUID]int64{}
	}
	savedIDs, userSkills := s.viewerState(user, ids)
	reputations := s.clientReputations(candidates)

	recommended := make([]questboarddto.QuestListItem, len(candidates))
	for i, q := range candidates {
		recommended[i] = s.questListItem(q, userSkills, savedIDs, applicantCounts, reputations)
	}
	sort.SliceStable(recommended, func(i, j int) bool {
		return recommended[i].MatchPercentage > recommended[j].MatchPercentage
	})
	if len(recommended) > 5 {
		recommended = recommended[:5]
	}

	return &questboarddto.QuestBoardSummaryResponse{
		KPIs: questboarddto.QuestBoardKPIs{
			AppliedCount:      int(applied),
			UnderReviewCount:  int(statusCounts[string(models.ApplicationPending)] + statusCounts[string(models.ApplicationUnderReview)]),
			ShortlistedCount:  int(statusCounts[string(models.ApplicationShortlisted)]),
			ActiveQuestsCount: len(activeQuests),
		},
		RecentApplications: recentItems,
		RecommendedQuests:  recommended,
	}, nil
}

// ============================================================
// 10. DeleteQuest — draft-only delete (owner only)
// ============================================================
func (s *questService) DeleteQuest(userID string, questID string) (*questboarddto.DeleteQuestResponse, error) {
	clientUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}
	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}
	if quest.ClientID != clientUUID {
		return nil, apperrors.ErrQuestNotOwner
	}
	if quest.Status != models.QuestStatusDraft {
		return nil, apperrors.ErrQuestNotEditable
	}
	if err := s.questRepo.DeleteQuest(qUUID); err != nil {
		return nil, fmt.Errorf("failed to delete quest draft: %w", err)
	}
	meta, _ := json.Marshal(map[string]interface{}{"title": quest.Title})
	_ = s.questRepo.CreateAuditLog(&models.AuditLog{
		UserID:   &clientUUID,
		Action:   "quest_draft_deleted",
		Entity:   "quest",
		EntityID: quest.ID.String(),
		Metadata: datatypes.JSON(meta),
	})
	return &questboarddto.DeleteQuestResponse{
		QuestID: quest.ID.String(),
		Message: "Quest draft deleted successfully",
	}, nil
}

// ============================================================
// 11. GetClientSummary — client quest-board KPIs
// ============================================================
func (s *questService) GetClientSummary(userID string) (*questboarddto.ClientQuestSummaryResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil || user == nil {
		return nil, apperrors.ErrUserNotFound
	}

	statusCounts, err := s.questRepo.CountQuestsByStatusForClient(userUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to count quests: %w", err)
	}
	appCounts, err := s.appRepo.CountByStatusForClient(userUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to count applications: %w", err)
	}

	var totalQuests int
	for _, count := range statusCounts {
		totalQuests += int(count)
	}
	var totalApps int
	for _, count := range appCounts {
		totalApps += int(count)
	}

	recent, err := s.questRepo.ListRecentQuestsByClient(userUUID, 5)
	if err != nil {
		return nil, fmt.Errorf("failed to list recent quests: %w", err)
	}
	ids := questIDs(recent)
	applicantCounts, err := s.questRepo.CountApplicantsByQuestIDs(ids)
	if err != nil {
		applicantCounts = map[uuid.UUID]int64{}
	}
	savedIDs, userSkills := s.viewerState(user, ids)
	reputations := s.clientReputations(recent)
	recentItems := make([]questboarddto.QuestListItem, len(recent))
	for i, q := range recent {
		recentItems[i] = s.questListItem(q, userSkills, savedIDs, applicantCounts, reputations)
	}

	openCount := int(statusCounts[string(models.QuestStatusOpen)] + statusCounts[string(models.QuestStatusPublished)])
	inProgressCount := int(statusCounts[string(models.QuestStatusInProgress)])

	kpis := questboarddto.ClientQuestSummaryKPIs{
		TotalQuests:             totalQuests,
		DraftQuests:             int(statusCounts[string(models.QuestStatusDraft)]),
		OpenQuests:              openCount,
		InProgressQuests:        inProgressCount,
		CompletedQuests:         int(statusCounts[string(models.QuestStatusCompleted)]),
		CancelledQuests:         int(statusCounts[string(models.QuestStatusCancelled)]),
		ActiveQuests:            openCount + inProgressCount,
		TotalApplications:       totalApps,
		TotalApplicants:         totalApps,
		PendingApplications:     int(appCounts[string(models.ApplicationPending)]),
		UnderReviewApplications: int(appCounts[string(models.ApplicationUnderReview)]),
		ShortlistedApplications: int(appCounts[string(models.ApplicationShortlisted)]),
		AcceptedApplications:    int(appCounts[string(models.ApplicationAccepted)]),
		RejectedApplications:    int(appCounts[string(models.ApplicationRejected)]),
		WithdrawnApplications:   int(appCounts[string(models.ApplicationWithdrawn)]),
	}
	return &questboarddto.ClientQuestSummaryResponse{
		ClientQuestSummaryKPIs: kpis,
		KPIs:                   kpis,
		RecentQuests:           recentItems,
	}, nil
}

// ============================================================
// 12. Activity feeds
// ============================================================
func (s *questService) ListQuestActivity(userID string, req questboarddto.ListQuestActivityInput) (*questboarddto.ListQuestActivityResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	limit := req.Limit
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	var questID *uuid.UUID
	if strings.TrimSpace(req.QuestID) != "" {
		parsed, err := uuid.Parse(req.QuestID)
		if err != nil {
			return nil, apperrors.ErrInvalidQuestID
		}
		questID = &parsed
	}
	activities, total, err := s.questRepo.ListActivitiesForUser(userUUID, page, limit, req.Days, questID)
	if err != nil {
		return nil, fmt.Errorf("failed to list quest activity: %w", err)
	}
	items := s.activityItems(activities)
	return &questboarddto.ListQuestActivityResponse{
		Activities: items,
		Total:      int(total),
		Page:       page,
		Limit:      limit,
	}, nil
}

func (s *questService) GetQuestActivity(userID string, questID string, req questboarddto.GetQuestActivityInput) (*questboarddto.QuestActivityResponse, error) {
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}
	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}
	if err := s.authorizeQuestActivity(userID, quest); err != nil {
		return nil, err
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	limit := req.Limit
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	activities, total, err := s.questRepo.ListActivitiesByQuestID(qUUID, page, limit, req.Days)
	if err != nil {
		return nil, fmt.Errorf("failed to list quest activity: %w", err)
	}
	return &questboarddto.QuestActivityResponse{
		QuestID:    quest.ID.String(),
		Total:      int(total),
		Page:       page,
		Limit:      limit,
		Activities: s.activityItems(activities),
	}, nil
}

func (s *questService) authorizeQuestActivity(userID string, quest *models.Quest) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return apperrors.ErrInvalidUserID
	}
	if quest.ClientID == userUUID {
		return nil
	}
	user, _ := s.userRepo.GetUserByID(userID)
	if user != nil && user.AccountType != nil && string(*user.AccountType) == string(models.AccountTypeAdmin) {
		return nil
	}
	if quest.AssignedFreelancerID != nil && *quest.AssignedFreelancerID == userUUID {
		return nil
	}
	if quest.AcceptedPartyID != nil {
		if members, err := s.partyRepo.GetMembers(*quest.AcceptedPartyID); err == nil {
			for _, m := range members {
				if m.UserID == userUUID && m.Status == models.MemberActive {
					return nil
				}
			}
		}
	}
	if app, _ := s.appRepo.FindByQuestAndFreelancer(quest.ID, userUUID); app != nil {
		return nil
	}
	return apperrors.ErrQuestNotVisible
}

func loadQuestProcess(repo questboardrepo.QuestRepository, questID uuid.UUID, app *models.QuestApplication) *questboarddto.QuestProcessResponse {
	var savedAt *time.Time
	if saved, err := repo.FindSavedQuest(app.FreelancerID, questID); err == nil && saved != nil {
		value := saved.CreatedAt
		if saved.SavedAt != nil {
			value = *saved.SavedAt
		}
		savedAt = &value
	}
	activityCount, _ := repo.CountActivitiesByQuestID(questID)
	return buildQuestProcess(questID, app, savedAt, int(activityCount))
}

func buildQuestProcess(questID uuid.UUID, app *models.QuestApplication, savedAt *time.Time, activityCount int) *questboarddto.QuestProcessResponse {
	submittedAt := applicationSubmittedAt(app)
	viewedAt := app.ViewedAt
	shortlistedAt := app.ShortlistedAt
	shortlisted := shortlistedAt != nil || app.Status == models.ApplicationShortlisted
	applicationID := app.ID.String()
	applicationStatus := string(app.Status)
	return &questboarddto.QuestProcessResponse{
		QuestID:                questID.String(),
		ApplicationID:          &applicationID,
		ApplicationStatus:      &applicationStatus,
		Saved:                  savedAt != nil,
		SavedAt:                savedAt,
		ApplicationSubmitted:   true,
		ApplicationSubmittedAt: &submittedAt,
		ApplicationViewed:      viewedAt != nil,
		ApplicationViewedAt:    viewedAt,
		Shortlisted:            shortlisted,
		ShortlistedAt:          shortlistedAt,
		Stages: []questboarddto.QuestProcessStage{
			{Key: "quest_saved", Label: "Quest saved", Completed: savedAt != nil, CompletedAt: savedAt},
			{Key: "application_submitted", Label: "Application submitted", Completed: true, CompletedAt: &submittedAt},
			{Key: "application_viewed_by_client", Label: "Application viewed by client", Completed: viewedAt != nil, CompletedAt: viewedAt},
			{Key: "shortlisted", Label: "Shortlisted", Completed: shortlisted, CompletedAt: shortlistedAt},
		},
		ActivityCount:  activityCount,
		HasActivityLog: activityCount > 0,
	}
}

func (s *questService) activityItems(activities []models.QuestActivity) []questboarddto.QuestActivityItem {
	items := make([]questboarddto.QuestActivityItem, len(activities))
	if len(activities) == 0 {
		return items
	}
	questIDs := make([]uuid.UUID, 0, len(activities))
	for i := range activities {
		questIDs = append(questIDs, activities[i].QuestID)
	}
	titles, _ := s.questRepo.GetQuestTitlesByIDs(questIDs)
	for i := range activities {
		a := activities[i]
		item := questboarddto.QuestActivityItem{
			ID:          a.ID.String(),
			QuestID:     a.QuestID.String(),
			QuestTitle:  titles[a.QuestID],
			ActionType:  string(a.ActionType),
			Type:        string(a.ActionType),
			Title:       a.Title,
			Description: a.Description,
			ActorID:     a.ActorID.String(),
			CreatedAt:   a.CreatedAt,
		}
		if a.Actor.FirstName != "" || a.Actor.LastName != "" {
			item.ActorName = strings.TrimSpace(a.Actor.FirstName + " " + a.Actor.LastName)
		}
		if a.MilestoneID != nil {
			value := a.MilestoneID.String()
			item.MilestoneID = &value
		}
		if a.TaskID != nil {
			value := a.TaskID.String()
			item.TaskID = &value
		}
		if len(a.Metadata) > 0 {
			var meta map[string]interface{}
			if err := json.Unmarshal(a.Metadata, &meta); err == nil {
				item.Metadata = meta
			}
		}
		items[i] = item
	}
	return items
}

// ============================================================
// Card enrichment helpers
// ============================================================

func questIDs(quests []models.Quest) []uuid.UUID {
	ids := make([]uuid.UUID, len(quests))
	for i := range quests {
		ids[i] = quests[i].ID
	}
	return ids
}

// publicMarketplaceStatuses are the only quest statuses a caller who does not
// own the quest may list (SEC-003 item 6).
func publicMarketplaceStatuses() []string {
	return []string{
		string(models.QuestStatusOpen),
		string(models.QuestStatusPublished),
	}
}

// isPublicMarketplaceStatus reports whether a requested status filter is one a
// non-owner may apply.
func isPublicMarketplaceStatus(status string) bool {
	for _, public := range publicMarketplaceStatuses() {
		if status == public {
			return true
		}
	}
	return false
}

// viewerState returns the caller's bookmarked quest ids and their lowercased
// skill set. Anonymous callers get empty maps.
func (s *questService) viewerState(viewer *models.User, ids []uuid.UUID) (map[uuid.UUID]bool, map[string]bool) {
	saved := map[uuid.UUID]bool{}
	skills := map[string]bool{}
	if viewer == nil {
		return saved, skills
	}
	if rows, err := s.questRepo.SavedQuestIDs(viewer.ID, ids); err == nil {
		saved = rows
	}
	if names, err := s.questRepo.GetUserSkillNames(viewer.ID); err == nil {
		skills = lowerSkillSet(names)
	}
	return saved, skills
}

func (s *questService) clientReputations(quests []models.Quest) map[uuid.UUID]questboardrepo.ClientReputation {
	clientIDs := make([]uuid.UUID, 0, len(quests))
	for i := range quests {
		clientIDs = append(clientIDs, quests[i].ClientID)
	}
	reps, err := s.questRepo.GetClientReputations(clientIDs)
	if err != nil {
		return map[uuid.UUID]questboardrepo.ClientReputation{}
	}
	return reps
}

func (s *questService) questListItem(q models.Quest, userSkills map[string]bool, saved map[uuid.UUID]bool, applicantCounts map[uuid.UUID]int64, reputations map[uuid.UUID]questboardrepo.ClientReputation) questboarddto.QuestListItem {
	skillNames := skillNamesOf(q.Skills)

	clientName := "Anonymous Client"
	if q.Client.FirstName != "" {
		clientName = strings.TrimSpace(q.Client.FirstName + " " + q.Client.LastName)
	}
	rep := reputations[q.ClientID]
	var memberSince *time.Time
	if !rep.MemberSince.IsZero() {
		value := rep.MemberSince
		memberSince = &value
	}

	return questboarddto.QuestListItem{
		ID:                    q.ID.String(),
		Title:                 q.Title,
		Description:           q.Description,
		Category:              q.Category,
		Complexity:            string(q.Complexity),
		BudgetINR:             utils.PaiseToRupees(q.BudgetMinor),
		TimelineDays:          q.TimelineDays,
		RequiredMinRank:       q.RequiredMinRank,
		Status:                string(q.Status),
		ClientID:              q.ClientID.String(),
		ClientName:            clientName,
		ClientRank:            q.Client.Rank,
		ClientRating:          rep.Rating,
		ClientReviewsCount:    rep.ReviewsCount,
		ClientQuestsPosted:    rep.QuestsPosted,
		ClientTotalQuests:     rep.QuestsPosted,
		ClientCompletedQuests: rep.QuestsCompleted,
		ClientQuestsCompleted: rep.QuestsCompleted,
		ClientTotalSpentINR:   utils.PaiseToRupees(rep.TotalSpentMinor),
		ClientTotalSpent:      utils.PaiseToRupees(rep.TotalSpentMinor),
		ClientVerified:        rep.Verified,
		ClientMemberSince:     memberSince,
		Skills:                skillNames,
		MilestoneCount:        len(q.Milestones),
		PublishedAt:           q.PublishedAt,
		CreatedAt:             q.CreatedAt,
		UpdatedAt:             q.UpdatedAt,
		QuestType:             string(q.QuestType),
		ApplicantsCount:       int(applicantCounts[q.ID]),
		ViewsCount:            q.ViewsCount,
		IsSaved:               saved[q.ID],
		MatchPercentage:       matchPercentage(skillNames, userSkills),
	}
}

func skillNamesOf(skills []models.QuestSkill) []string {
	names := make([]string, len(skills))
	for i, sk := range skills {
		names[i] = sk.Name
	}
	return names
}

func lowerSkillSet(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		if v := strings.ToLower(strings.TrimSpace(name)); v != "" {
			out[v] = true
		}
	}
	return out
}

// matchPercentage is the share of the quest's required skills the caller has.
func matchPercentage(questSkillNames []string, userSkills map[string]bool) int {
	if len(questSkillNames) == 0 || len(userSkills) == 0 {
		return 0
	}
	hits := 0
	for _, name := range questSkillNames {
		if userSkills[strings.ToLower(strings.TrimSpace(name))] {
			hits++
		}
	}
	return hits * 100 / len(questSkillNames)
}

// splitCSV is the lenient parser for comma-separated query params.
func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// timelineBounds maps a timeline bucket to inclusive day bounds.
func timelineBounds(bucket string) (*int, *int) {
	switch strings.TrimSpace(bucket) {
	case "under_7":
		max := 6
		return nil, &max
	case "7_15":
		min, max := 7, 15
		return &min, &max
	case "15_30":
		min, max := 15, 30
		return &min, &max
	case "30_plus":
		min := 31
		return &min, nil
	default:
		return nil, nil
	}
}
