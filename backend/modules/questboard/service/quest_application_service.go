package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"techguild-backend/apperrors"
	authrepo "techguild-backend/modules/auth/repository"
	partyrepo "techguild-backend/modules/party/repository"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardrepo "techguild-backend/modules/questboard/repository"
	"time"

	chatsvc "techguild-chat/services"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"
)

const (
	ClientFeePercent     = 5.0
	FreelancerFeePercent = 5.0
)

var ()

type QuestApplicationService interface {
	ApplyToQuest(userID, questID string, req questboarddto.ApplyQuestBody) (*questboarddto.ApplyQuestResponse, error)
	ListApplications(userID, questID, status string, page, limit int) (*questboarddto.ListApplicationsResponse, error)
	AcceptApplication(userID, questID, applicationID string) (*questboarddto.AcceptApplicationResponse, error)
	RejectApplication(userID, questID, applicationID, reason string) (*questboarddto.RejectApplicationResponse, error)
	WithdrawApplication(userID, questID, applicationID string) (*questboarddto.WithdrawApplicationResponse, error)
	MyWork(userID, status string) (*questboarddto.MyWorkResponse, error)
}

type questApplicationService struct {
	appRepo   questboardrepo.QuestApplicationRepository
	questRepo questboardrepo.QuestRepository
	userRepo  authrepo.UserRepository
	partyRepo *partyrepo.PartyRepository
}

func NewQuestApplicationService() QuestApplicationService {
	return &questApplicationService{
		appRepo:   questboardrepo.NewQuestApplicationRepository(),
		questRepo: questboardrepo.NewQuestRepository(),
		userRepo:  authrepo.NewUserRepository(),
		partyRepo: partyrepo.NewPartyRepository(),
	}
}

func isFreelancerAccount(user *models.User) bool {
	if user == nil || user.AccountType == nil {
		return false
	}
	at := string(*user.AccountType)
	return at == string(models.AccountTypeIndividual) ||
		at == string(models.AccountTypeAgencyAdmin)
}

// ============ 1. APPLY ============
func (s *questApplicationService) ApplyToQuest(userID, questID string, req questboarddto.ApplyQuestBody) (*questboarddto.ApplyQuestResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil || user == nil {
		return nil, apperrors.ErrUserNotFound
	}
	if !isFreelancerAccount(user) {
		return nil, apperrors.ErrFreelancerOnly
	}
	switch user.Status {
	case models.StatusActive:
		// OK
	case models.StatusSuspended, models.StatusRejected, models.StatusDeleted:
		return nil, apperrors.ErrFreelancerNotVerified
	default:
		// pending_verification etc. — require approved verification
		vRec, err := s.userRepo.GetVerificationRecordByUserID(userID)
		if err != nil || vRec == nil || vRec.Status != models.VerificationApproved {
			return nil, apperrors.ErrFreelancerNotVerified
		}
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}
	if quest.Status != models.QuestStatusOpen && quest.Status != models.QuestStatusPublished {
		return nil, apperrors.ErrQuestNotOpenForApplications
	}
	if quest.ClientID == userUUID {
		return nil, apperrors.ErrCannotApplyOwnQuest
	}

	// Determine if applying as party
	var partyID *uuid.UUID
	if strings.TrimSpace(req.PartyID) != "" {
		pUUID, err := uuid.Parse(req.PartyID)
		if err != nil {
			return nil, errors.New("invalid party_id")
		}
		party, err := s.partyRepo.FindByID(pUUID)
		if err != nil || party == nil {
			return nil, errors.New("party not found")
		}
		if party.LeaderID != userUUID {
			return nil, apperrors.ErrOnlyPartyLeadAllowed
		}
		if !party.IsVerified {
			return nil, apperrors.ErrPartyNotVerified
		}

		partyRank := user.Rank
		if partyRank == "" {
			partyRank = models.RankF
		}
		for _, m := range party.Members {
			if m.Status == models.MemberActive && m.User.Rank != "" {
				if utils.CompareRanks(m.User.Rank, partyRank) > 0 {
					partyRank = m.User.Rank
				}
			}
		}
		if !utils.IsRankSufficient(partyRank, quest.RequiredMinRank) {
			return nil, apperrors.ErrFreelancerRankInsufficient
		}

		// Party skill match
		if len(quest.Skills) > 0 {
			partySkills, err := s.partyRepo.GetSkills(party.ID)
			if err == nil {
				skillMap := make(map[string]bool)
				for _, ps := range partySkills {
					skillMap[strings.ToLower(strings.TrimSpace(ps.SkillName))] = true
				}
				matched := 0
				for _, qs := range quest.Skills {
					if skillMap[strings.ToLower(strings.TrimSpace(qs.Name))] {
						matched++
					}
				}
				if (float64(matched)/float64(len(quest.Skills)))*100.0 < 60.0 {
					return nil, apperrors.ErrPartySkillMatchInsufficient
				}
			}
		}

		partyID = &pUUID
	} else {
		// Individual rank check
		userRank := user.Rank
		if userRank == "" {
			userRank = models.RankF
		}
		if !utils.IsRankSufficient(userRank, quest.RequiredMinRank) {
			return nil, apperrors.ErrFreelancerRankInsufficient
		}
	}
	// Validate inputs FIRST (so reapply block can reuse them).
	// 1-click apply: the cover letter may be empty and the budget may be
	// omitted, in which case it defaults to the quest's full fixed budget.
	cover := strings.TrimSpace(req.CoverLetter)

	proposedPaise := quest.BudgetMinor
	if req.ProposedBudget > 0 {
		proposedPaise = utils.RupeesToPaise(req.ProposedBudget)
	}
	if proposedPaise > quest.BudgetMinor {
		return nil, apperrors.ErrProposedBudgetExceedsQuest
	}

	currency := strings.TrimSpace(req.Currency)
	if currency == "" {
		currency = "INR"
	}

	// Duplicate / re-apply check
	if existing, _ := s.appRepo.FindByQuestAndFreelancer(qUUID, userUUID); existing != nil {
		if existing.Status != models.ApplicationWithdrawn {
			return nil, apperrors.ErrAlreadyApplied
		}
		// Reactivate the withdrawn application with new details
		existing.Status = models.ApplicationPending
		existing.CoverLetter = cover
		existing.ProposedBudget = proposedPaise
		existing.Currency = currency
		existing.EstimatedDuration = strings.TrimSpace(req.EstimatedDuration)
		existing.WithdrawnAt = nil
		if err := s.appRepo.Update(existing); err != nil {
			return nil, fmt.Errorf("failed to reapply: %w", err)
		}
		proposedINR := utils.PaiseToRupees(existing.ProposedBudget)
		netPayout := proposedINR * (1.0 - FreelancerFeePercent/100.0)
		return &questboarddto.ApplyQuestResponse{
			ApplicationID:         existing.ID.String(),
			QuestID:               existing.QuestID.String(),
			Status:                string(existing.Status),
			ProposedBudgetINR:     proposedINR,
			EstimatedNetPayoutINR: netPayout,
			CreatedAt:             existing.CreatedAt,
			Message:               "Application resubmitted successfully",
		}, nil
	}

	app := &models.QuestApplication{
		QuestID:           qUUID,
		FreelancerID:      userUUID,
		PartyID:           partyID,
		CoverLetter:       cover,
		ProposedBudget:    proposedPaise,
		Currency:          currency,
		EstimatedDuration: strings.TrimSpace(req.EstimatedDuration),
		Status:            models.ApplicationPending,
	}

	if err := s.appRepo.Create(app); err != nil {
		return nil, fmt.Errorf("failed to submit application: %w", err)
	}

	proposedINR := utils.PaiseToRupees(app.ProposedBudget)
	netPayout := proposedINR * (1.0 - FreelancerFeePercent/100.0)

	return &questboarddto.ApplyQuestResponse{
		ApplicationID:         app.ID.String(),
		QuestID:               app.QuestID.String(),
		Status:                string(app.Status),
		ProposedBudgetINR:     proposedINR,
		EstimatedNetPayoutINR: netPayout,
		CreatedAt:             app.CreatedAt,
		Message:               "Application submitted successfully",
	}, nil
}

// ============ 2. LIST ============
func (s *questApplicationService) ListApplications(userID, questID, status string, page, limit int) (*questboarddto.ListApplicationsResponse, error) {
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

	// Client sees all
	if quest.ClientID == userUUID {
		offset := (page - 1) * limit

		apps, total, err := s.appRepo.ListByQuestIDPaginated(qUUID, status, limit, offset)
		if err != nil {
			return nil, fmt.Errorf("failed to list applications: %w", err)
		}

		items := make([]questboarddto.ApplicationItem, len(apps))
		for i := range apps {
			items[i] = toApplicationItem(&apps[i])
		}

		return &questboarddto.ListApplicationsResponse{
			Applications: items,
			Total:        int(total),
			Page:         page,
			Limit:        limit,
		}, nil
	}

	// Freelancer/party lead sees only their own application
	own, _ := s.appRepo.FindByQuestAndFreelancer(qUUID, userUUID)
	if own == nil {
		return &questboarddto.ListApplicationsResponse{Applications: []questboarddto.ApplicationItem{}, Total: 0, Page: page, Limit: limit}, nil
	}
	// Preload Freelancer + Party for response
	full, err := s.appRepo.FindByID(own.ID)
	if err != nil || full == nil {
		return nil, apperrors.ErrApplicationNotFound
	}
	return &questboarddto.ListApplicationsResponse{
		Applications: []questboarddto.ApplicationItem{toApplicationItem(full)},
		Total:        1,
		Page:         page,
		Limit:        limit,
	}, nil
}

func toApplicationItem(a *models.QuestApplication) questboarddto.ApplicationItem {
	name := strings.TrimSpace(a.Freelancer.FirstName + " " + a.Freelancer.LastName)
	if name == "" {
		name = "Freelancer"
	}
	item := questboarddto.ApplicationItem{
		ID:                a.ID.String(),
		FreelancerID:      a.FreelancerID.String(),
		FreelancerName:    name,
		FreelancerRank:    a.Freelancer.Rank,
		CoverLetter:       a.CoverLetter,
		ProposedBudgetINR: utils.PaiseToRupees(a.ProposedBudget),
		Currency:          a.Currency,
		EstimatedDuration: a.EstimatedDuration,
		Status:            string(a.Status),
		CreatedAt:         a.CreatedAt,
		IsAgency:          a.PartyID != nil,
	}
	if a.PartyID != nil {
		pid := a.PartyID.String()
		item.PartyID = &pid
		if a.Party != nil {
			pn := a.Party.Name
			item.PartyName = &pn
		}
	}
	return item
}

// ============ 3. ACCEPT (Client picks winner) ============
func (s *questApplicationService) AcceptApplication(userID, questID, applicationID string) (*questboarddto.AcceptApplicationResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}
	aUUID, err := uuid.Parse(applicationID)
	if err != nil {
		return nil, apperrors.ErrApplicationNotFound
	}

	var quest *models.Quest
	var app *models.QuestApplication
	var chat *models.QuestChatChannel
	var otherApps []models.QuestApplication
	var now time.Time

	// Lock the quest row for the whole read-check-write so two concurrent accepts
	// cannot both observe `open` and both win.
	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		questRepo := questboardrepo.NewQuestRepositoryTx(tx)
		appRepo := questboardrepo.NewQuestApplicationRepositoryTx(tx)

		quest, err = questRepo.FindByIDForUpdate(qUUID)
		if err != nil || quest == nil {
			return apperrors.ErrQuestNotFound
		}
		if quest.ClientID != userUUID {
			return apperrors.ErrOnlyClientCanReview
		}
		if quest.Status != models.QuestStatusOpen && quest.Status != models.QuestStatusPublished {
			return apperrors.ErrQuestNotOpenForApplications
		}

		app, err = appRepo.FindByID(aUUID)
		if err != nil || app == nil || app.QuestID != qUUID {
			return apperrors.ErrApplicationNotFound
		}
		if app.Status != models.ApplicationPending {
			return apperrors.ErrApplicationNotPending
		}

		now = time.Now()

		// Accept
		app.Status = models.ApplicationAccepted
		app.AcceptedAt = &now

		// Update quest — set assigned freelancer AND accepted party (if agency)
		quest.Status = models.QuestStatusInProgress
		quest.AssignedFreelancerID = &app.FreelancerID
		quest.AcceptedPartyID = app.PartyID // nil for individual

		// Auto-reject other pending apps
		pendingApps, _ := appRepo.ListByQuestID(qUUID, string(models.ApplicationPending))
		otherApps = make([]models.QuestApplication, 0, len(pendingApps))
		for i := range pendingApps {
			if pendingApps[i].ID == app.ID {
				continue
			}
			pendingApps[i].Status = models.ApplicationRejected
			pendingApps[i].RejectedAt = &now
			pendingApps[i].RejectReason = "Another applicant was selected"
			otherApps = append(otherApps, pendingApps[i])
		}

		// Chat channel
		chatType := "direct_client"
		var chatPartyID *uuid.UUID
		if app.PartyID != nil {
			chatType = "party_client"
			chatPartyID = app.PartyID
		}
		chat = &models.QuestChatChannel{
			QuestID:   quest.ID,
			PartyID:   chatPartyID,
			Name:      fmt.Sprintf("Quest: %s", quest.Title),
			Type:      chatType,
			CreatedAt: now,
			UpdatedAt: now,
		}

		activity := &models.QuestActivity{
			QuestID:     quest.ID,
			ActorID:     userUUID,
			ActionType:  models.ActivityQuestAssigned,
			Title:       fmt.Sprintf("Quest assigned to %s", strings.TrimSpace(app.Freelancer.FirstName+" "+app.Freelancer.LastName)),
			Description: "Client accepted an application and assigned the quest.",
			CreatedAt:   now,
		}

		meta, _ := json.Marshal(map[string]interface{}{
			"application_id": app.ID.String(),
			"freelancer_id":  app.FreelancerID.String(),
			"party_id":       app.PartyID,
		})
		audit := &models.AuditLog{
			UserID:   &userUUID,
			Action:   "application_accepted",
			Entity:   "quest_application",
			EntityID: app.ID.String(),
			Metadata: datatypes.JSON(meta),
		}

		return appRepo.AcceptApplicationAtomic(tx, app, quest, otherApps, chat, activity, audit)
	})
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound),
			errors.Is(err, apperrors.ErrOnlyClientCanReview),
			errors.Is(err, apperrors.ErrQuestNotOpenForApplications),
			errors.Is(err, apperrors.ErrApplicationNotFound),
			errors.Is(err, apperrors.ErrApplicationNotPending):
			return nil, err
		default:
			return nil, fmt.Errorf("failed to accept application: %w", err)
		}
	}

	closeTemporaryChatsForQuest(quest.ID)

	chatChannelID := chat.ID.String()
	chatCtx, cancelChat := context.WithTimeout(context.Background(), 10*time.Second)
	chatChannel, chatErr := chatsvc.NewChannelService(postgres.DB, nil).AutoCreateQuestChannel(
		chatCtx, quest.ID, userUUID, app.PartyID, &app.FreelancerID, quest.Title,
	)
	cancelChat()
	if chatErr != nil {
		log.Printf("[QuestApplicationService] failed to auto-create chat channel for quest %s: %v", quest.ID, chatErr)
	} else if chatChannel != nil {
		chatChannelID = chatChannel.ID
	}

	resp := &questboarddto.AcceptApplicationResponse{
		ApplicationID:     app.ID.String(),
		QuestID:           quest.ID.String(),
		FreelancerID:      app.FreelancerID.String(),
		FreelancerName:    strings.TrimSpace(app.Freelancer.FirstName + " " + app.Freelancer.LastName),
		ApplicationStatus: string(app.Status),
		QuestStatus:       string(quest.Status),
		ChatChannelID:     chatChannelID,
		AutoRejectedCount: len(otherApps),
		AcceptedAt:        now,
		IsAgency:          app.PartyID != nil,
		Message:           "Application accepted and quest assigned",
	}
	if app.PartyID != nil {
		pid := app.PartyID.String()
		resp.PartyID = &pid
		if app.Party != nil {
			pn := app.Party.Name
			resp.PartyName = &pn
		}
	}
	return resp, nil
}

// ============ 4. REJECT ============
func (s *questApplicationService) RejectApplication(userID, questID, applicationID, reason string) (*questboarddto.RejectApplicationResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}
	aUUID, err := uuid.Parse(applicationID)
	if err != nil {
		return nil, apperrors.ErrApplicationNotFound
	}

	quest, err := s.questRepo.FindByID(qUUID)
	if err != nil || quest == nil {
		return nil, apperrors.ErrQuestNotFound
	}
	if quest.ClientID != userUUID {
		return nil, apperrors.ErrOnlyClientCanReview
	}

	app, err := s.appRepo.FindByID(aUUID)
	if err != nil || app == nil || app.QuestID != qUUID {
		return nil, apperrors.ErrApplicationNotFound
	}
	if app.Status != models.ApplicationPending {
		return nil, apperrors.ErrApplicationNotPending
	}

	now := time.Now()
	app.Status = models.ApplicationRejected
	app.RejectedAt = &now
	app.RejectReason = strings.TrimSpace(reason)

	if err := s.appRepo.Update(app); err != nil {
		return nil, fmt.Errorf("failed to reject: %w", err)
	}
	closeTemporaryChatsForApplication(app.ID)
	return &questboarddto.RejectApplicationResponse{
		ApplicationID: app.ID.String(),
		Status:        string(app.Status),
		Message:       "Application rejected",
	}, nil
}

// ============ 5. WITHDRAW ============
func (s *questApplicationService) WithdrawApplication(userID, questID, applicationID string) (*questboarddto.WithdrawApplicationResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	qUUID, err := uuid.Parse(questID)
	if err != nil {
		return nil, apperrors.ErrInvalidQuestID
	}
	aUUID, err := uuid.Parse(applicationID)
	if err != nil {
		return nil, apperrors.ErrApplicationNotFound
	}

	app, err := s.appRepo.FindByID(aUUID)
	if err != nil || app == nil || app.QuestID != qUUID {
		return nil, apperrors.ErrApplicationNotFound
	}
	if app.FreelancerID != userUUID {
		return nil, apperrors.ErrNotApplicationOwner
	}
	if app.Status != models.ApplicationPending {
		return nil, apperrors.ErrApplicationNotPending
	}

	now := time.Now()
	app.Status = models.ApplicationWithdrawn
	app.WithdrawnAt = &now

	if err := s.appRepo.Update(app); err != nil {
		return nil, fmt.Errorf("failed to withdraw: %w", err)
	}
	closeTemporaryChatsForApplication(app.ID)
	return &questboarddto.WithdrawApplicationResponse{
		ApplicationID: app.ID.String(),
		Status:        string(app.Status),
		Message:       "Application withdrawn",
	}, nil
}

// ============ 6. MY WORK (freelancer's accepted quests) ============
func (s *questApplicationService) MyWork(userID, status string) (*questboarddto.MyWorkResponse, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}

	if status == "" {
		status = string(models.QuestStatusInProgress)
	}

	quests, err := s.questRepo.ListAssignedQuests(userUUID, status)
	if err != nil {
		return nil, fmt.Errorf("failed to list my work: %w", err)
	}

	items := make([]questboarddto.MyWorkItem, len(quests))
	for i, q := range quests {
		clientName := "Client"
		if q.Client.FirstName != "" {
			clientName = strings.TrimSpace(q.Client.FirstName + " " + q.Client.LastName)
		}
		items[i] = questboarddto.MyWorkItem{
			QuestID:        q.ID.String(),
			Title:          q.Title,
			Description:    q.Description,
			Category:       q.Category,
			BudgetINR:      utils.PaiseToRupees(q.BudgetMinor),
			Status:         string(q.Status),
			ClientID:       q.ClientID.String(),
			ClientName:     clientName,
			IsAgency:       q.AcceptedPartyID != nil,
			MilestoneCount: len(q.Milestones),
			AcceptedAt:     nil, // can add later from audit
		}
	}

	return &questboarddto.MyWorkResponse{Quests: items, Total: len(items)}, nil
}
