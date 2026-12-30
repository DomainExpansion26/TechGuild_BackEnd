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
	"github.com/lib/pq"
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
	ListApplications(userID, questID, status, search string, page, limit int) (*questboarddto.ListApplicationsResponse, error)
	GetApplication(userID, questID, applicationID string) (*questboarddto.GetApplicationResponse, error)
	ReviseApplication(userID, questID, applicationID string, req questboarddto.ReviseApplicationBody) (*questboarddto.ReviseApplicationResponse, error)
	ShortlistApplication(userID, questID, applicationID string) (*questboarddto.ShortlistApplicationResponse, error)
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

func normalizePaymentType(raw string) (models.PaymentType, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return models.PaymentTypeMilestoneWise, nil
	}
	switch models.PaymentType(value) {
	case models.PaymentTypeMilestoneWise, models.PaymentTypeAdvancePlusCompletion:
		return models.PaymentType(value), nil
	default:
		return "", apperrors.ErrInvalidPaymentType
	}
}

func normalizeApplicationAvailability(raw string) (models.ApplicationAvailability, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.NewReplacer(" ", "_", "-", "_").Replace(value)
	switch value {
	case "", "available_now":
		return models.ApplicationAvailabilityAvailableNow, nil
	case "within_7_days", "within_7":
		return models.ApplicationAvailabilityWithin7Days, nil
	case "within_14_days", "within_14":
		return models.ApplicationAvailabilityWithin14Days, nil
	default:
		return "", apperrors.ErrInvalidAvailability
	}
}

func applicationAvailabilityLabel(value models.ApplicationAvailability) string {
	switch value {
	case models.ApplicationAvailabilityWithin7Days:
		return "Within 7 days"
	case models.ApplicationAvailabilityWithin14Days:
		return "Within 14 days"
	default:
		return "Available now"
	}
}

func validatePaymentTerms(paymentType models.PaymentType, advancePercentage int) error {
	if advancePercentage < 0 || advancePercentage > 100 {
		return apperrors.ErrInvalidAdvancePercentage
	}
	return nil
}

func cleanSkills(skills []string) []string {
	out := make([]string, 0, len(skills))
	seen := make(map[string]bool, len(skills))
	for _, skill := range skills {
		value := strings.TrimSpace(skill)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	return out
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
	if !req.CommitmentAccepted {
		return nil, apperrors.ErrCommitmentRequired
	}
	paymentType, err := normalizePaymentType(req.PaymentType)
	if err != nil {
		return nil, err
	}
	if err := validatePaymentTerms(paymentType, req.AdvancePercentage); err != nil {
		return nil, err
	}
	availability, err := normalizeApplicationAvailability(req.Availability)
	if err != nil {
		return nil, err
	}
	highlightedSkills := cleanSkills(req.HighlightedSkills)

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
		now := time.Now()
		existing.Status = models.ApplicationPending
		existing.SubmittedAt = &now
		existing.CoverLetter = cover
		existing.ProposedBudget = proposedPaise
		existing.Currency = currency
		existing.EstimatedDuration = strings.TrimSpace(req.EstimatedDuration)
		existing.Availability = availability
		existing.HighlightedSkills = pq.StringArray(highlightedSkills)
		existing.PaymentType = paymentType
		existing.AdvancePercentage = req.AdvancePercentage
		existing.CommitmentAccepted = true
		existing.ViewedAt = nil
		existing.ShortlistedAt = nil
		existing.RejectedAt = nil
		existing.WithdrawnAt = nil
		existing.RejectReason = ""
		if err := s.appRepo.Update(existing); err != nil {
			return nil, fmt.Errorf("failed to reapply: %w", err)
		}
		_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
			QuestID:     qUUID,
			ActorID:     userUUID,
			ActionType:  models.ActivityApplicationSubmitted,
			Title:       "Application resubmitted",
			Description: fmt.Sprintf("%s resubmitted an application for %s", strings.TrimSpace(user.FirstName+" "+user.LastName), quest.Title),
		})
		proposedINR := utils.PaiseToRupees(existing.ProposedBudget)
		netPayout := proposedINR * (1.0 - FreelancerFeePercent/100.0)
		return &questboarddto.ApplyQuestResponse{
			ApplicationID:         existing.ID.String(),
			QuestID:               existing.QuestID.String(),
			Status:                string(existing.Status),
			ProposedBudgetINR:     proposedINR,
			EstimatedNetPayoutINR: netPayout,
			Availability:          applicationAvailabilityLabel(existing.Availability),
			CreatedAt:             existing.CreatedAt,
			SubmittedAt:           now,
			Message:               "Application resubmitted successfully",
		}, nil
	}

	now := time.Now()
	app := &models.QuestApplication{
		QuestID:            qUUID,
		FreelancerID:       userUUID,
		PartyID:            partyID,
		CoverLetter:        cover,
		ProposedBudget:     proposedPaise,
		Currency:           currency,
		EstimatedDuration:  strings.TrimSpace(req.EstimatedDuration),
		Availability:       availability,
		HighlightedSkills:  pq.StringArray(highlightedSkills),
		PaymentType:        paymentType,
		AdvancePercentage:  req.AdvancePercentage,
		CommitmentAccepted: true,
		Status:             models.ApplicationPending,
		SubmittedAt:        &now,
	}

	if err := s.appRepo.Create(app); err != nil {
		return nil, fmt.Errorf("failed to submit application: %w", err)
	}

	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     qUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityApplicationSubmitted,
		Title:       "New application received",
		Description: fmt.Sprintf("%s applied for %s", strings.TrimSpace(user.FirstName+" "+user.LastName), quest.Title),
	})

	proposedINR := utils.PaiseToRupees(app.ProposedBudget)
	netPayout := proposedINR * (1.0 - FreelancerFeePercent/100.0)

	return &questboarddto.ApplyQuestResponse{
		ApplicationID:         app.ID.String(),
		QuestID:               app.QuestID.String(),
		Status:                string(app.Status),
		ProposedBudgetINR:     proposedINR,
		EstimatedNetPayoutINR: netPayout,
		Availability:          applicationAvailabilityLabel(app.Availability),
		CreatedAt:             app.CreatedAt,
		SubmittedAt:           applicationSubmittedAt(app),
		Message:               "Application submitted successfully",
	}, nil
}

// ============ 2. LIST ============
func (s *questApplicationService) ListApplications(userID, questID, status, search string, page, limit int) (*questboarddto.ListApplicationsResponse, error) {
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

		apps, total, err := s.appRepo.ListByQuestIDPaginated(qUUID, status, search, limit, offset)
		if err != nil {
			return nil, fmt.Errorf("failed to list applications: %w", err)
		}

		items := s.applicationItems(apps, quest)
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
	items := s.applicationItems([]models.QuestApplication{*full}, quest)
	return &questboarddto.ListApplicationsResponse{
		Applications: items,
		Total:        1,
		Page:         page,
		Limit:        limit,
	}, nil
}

func (s *questApplicationService) applicationItems(apps []models.QuestApplication, quest *models.Quest) []questboarddto.ApplicationItem {
	items := make([]questboarddto.ApplicationItem, len(apps))
	if len(apps) == 0 {
		return items
	}

	userIDs := make([]uuid.UUID, 0, len(apps))
	for i := range apps {
		userIDs = append(userIDs, apps[i].FreelancerID)
	}
	individuals, _ := s.appRepo.GetIndividualProfilesByUserIDs(userIDs)
	agencies, _ := s.appRepo.GetAgencyProfilesByUserIDs(userIDs)
	stats, _ := s.appRepo.GetFreelancerStats(userIDs)

	for i := range apps {
		items[i] = buildApplicationItem(&apps[i], quest, individuals, agencies, stats)
	}
	return items
}

func (s *questApplicationService) applicationItem(app *models.QuestApplication, quest *models.Quest) questboarddto.ApplicationItem {
	items := s.applicationItems([]models.QuestApplication{*app}, quest)
	if len(items) == 0 {
		return questboarddto.ApplicationItem{}
	}
	return items[0]
}

func applicationSubmittedAt(app *models.QuestApplication) time.Time {
	if app.SubmittedAt != nil {
		return *app.SubmittedAt
	}
	return app.CreatedAt
}

func applicationNextStep(app *models.QuestApplication) *questboarddto.ApplicationNextStep {
	if app == nil || app.Status != models.ApplicationAccepted {
		return nil
	}
	step := &questboarddto.ApplicationNextStep{
		Key:                  "create_milestones",
		Title:                "Create your milestones",
		Message:              "You've been hired! Go to Task Management to create your milestones and send them to the client for approval. Once the milestones are approved, you can start working.",
		PrimaryAction:        "go_to_task_management",
		PrimaryActionLabel:   "Go to Task Management",
		SecondaryAction:      "view_quest",
		SecondaryActionLabel: "View Quest",
	}
	if app.PaymentType == models.PaymentTypeAdvancePlusCompletion && app.AdvancePercentage > 0 {
		step.Key = "await_advance_payment"
		step.Title = "Client makes the advance payment"
		step.Message = "You've been hired! Once you receive the advance payment, go to Task Management to create your milestones and send them to the client for approval. Once the milestones are approved, you can start working."
	}
	return step
}

func buildApplicationItem(
	a *models.QuestApplication,
	quest *models.Quest,
	individuals map[uuid.UUID]models.IndividualProfile,
	agencies map[uuid.UUID]models.AgencyProfile,
	stats map[uuid.UUID]questboardrepo.FreelancerStats,
) questboarddto.ApplicationItem {
	name := strings.TrimSpace(a.Freelancer.FirstName + " " + a.Freelancer.LastName)
	if name == "" {
		name = "Freelancer"
	}
	item := questboarddto.ApplicationItem{
		ID:                 a.ID.String(),
		FreelancerID:       a.FreelancerID.String(),
		FreelancerName:     name,
		FreelancerRank:     a.Freelancer.Rank,
		FreelancerEmail:    a.Freelancer.Email,
		CoverLetter:        a.CoverLetter,
		ProposedBudgetINR:  utils.PaiseToRupees(a.ProposedBudget),
		Currency:           a.Currency,
		EstimatedDuration:  a.EstimatedDuration,
		Availability:       applicationAvailabilityLabel(a.Availability),
		HighlightedSkills:  []string(a.HighlightedSkills),
		PaymentType:        string(a.PaymentType),
		AdvancePercentage:  a.AdvancePercentage,
		CommitmentAccepted: a.CommitmentAccepted,
		Status:             string(a.Status),
		SubmittedAt:        applicationSubmittedAt(a),
		ViewedAt:           a.ViewedAt,
		ShortlistedAt:      a.ShortlistedAt,
		AcceptedAt:         a.AcceptedAt,
		RejectedAt:         a.RejectedAt,
		WithdrawnAt:        a.WithdrawnAt,
		RejectReason:       a.RejectReason,
		NextStep:           applicationNextStep(a),
		CreatedAt:          a.CreatedAt,
		UpdatedAt:          a.UpdatedAt,
		IsAgency:           a.PartyID != nil,
	}
	if item.HighlightedSkills == nil {
		item.HighlightedSkills = []string{}
	}
	if item.PaymentType == "" {
		item.PaymentType = string(models.PaymentTypeMilestoneWise)
	}
	if quest != nil {
		item.QuestID = quest.ID.String()
		item.QuestTitle = quest.Title
	}
	if a.Freelancer.Phone != nil {
		item.FreelancerPhone = *a.Freelancer.Phone
	}
	if profile, ok := individuals[a.FreelancerID]; ok {
		item.FreelancerAvatarURL = profile.AvatarURL
		item.FreelancerBio = profile.Bio
		item.FreelancerHeadline = profile.Headline
		item.FreelancerCountry = profile.Country
		item.FreelancerCity = profile.City
		item.FreelancerLocation = strings.TrimSpace(strings.Join(nonEmpty(profile.City, profile.State, profile.Country), ", "))
		item.FreelancerExperienceLevel = profile.ExperienceLevel
		item.FreelancerAvailability = profile.Availability
		item.FreelancerSkills = []string(profile.Skills)
		if item.FreelancerPhone == "" && profile.Phone != nil {
			item.FreelancerPhone = *profile.Phone
		}
	} else if profile, ok := agencies[a.FreelancerID]; ok {
		item.FreelancerAvatarURL = profile.LogoURL
		item.FreelancerBio = profile.Description
		item.FreelancerHeadline = profile.AgencyName
		item.FreelancerCountry = profile.Country
		item.FreelancerCity = profile.City
		item.FreelancerLocation = strings.TrimSpace(strings.Join(nonEmpty(profile.City, profile.State, profile.Country), ", "))
		item.FreelancerSkills = []string(profile.ServicesOffered)
		if item.FreelancerPhone == "" && profile.Phone != nil {
			item.FreelancerPhone = *profile.Phone
		}
	}
	if st, ok := stats[a.FreelancerID]; ok {
		item.FreelancerRating = st.Rating
		item.FreelancerReviewsCount = st.ReviewsCount
		item.FreelancerCompletedQuests = st.CompletedQuests
		item.FreelancerVerified = st.Verified
	}
	item.Email = item.FreelancerEmail
	item.Phone = item.FreelancerPhone
	item.AvatarURL = item.FreelancerAvatarURL
	item.Bio = item.FreelancerBio
	item.Headline = item.FreelancerHeadline
	item.Location = item.FreelancerLocation
	item.Country = item.FreelancerCountry
	item.City = item.FreelancerCity
	item.ExperienceLevel = item.FreelancerExperienceLevel
	item.Skills = item.FreelancerSkills
	item.Rating = item.FreelancerRating
	item.ReviewsCount = item.FreelancerReviewsCount
	item.CompletedQuests = item.FreelancerCompletedQuests
	item.Verified = item.FreelancerVerified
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

func nonEmpty(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

// ============ 2b. GET DETAIL ============
func (s *questApplicationService) GetApplication(userID, questID, applicationID string) (*questboarddto.GetApplicationResponse, error) {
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
	app, err := s.appRepo.FindByID(aUUID)
	if err != nil || app == nil || app.QuestID != qUUID {
		return nil, apperrors.ErrApplicationNotFound
	}

	isOwner := quest.ClientID == userUUID
	isApplicant := app.FreelancerID == userUUID
	if !isOwner && !isApplicant {
		return nil, apperrors.ErrNotApplicationOwner
	}

	if isOwner && app.ViewedAt == nil {
		now := time.Now()
		app.ViewedAt = &now
		movedToReview := false
		if app.Status == models.ApplicationPending {
			app.Status = models.ApplicationUnderReview
			movedToReview = true
		}
		if err := s.appRepo.Update(app); err != nil {
			return nil, fmt.Errorf("failed to mark application viewed: %w", err)
		}
		if movedToReview {
			_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
				QuestID:     qUUID,
				ActorID:     userUUID,
				ActionType:  models.ActivityApplicationUnderReview,
				Title:       "Application moved to under review",
				Description: fmt.Sprintf("Client opened %s's application for %s", strings.TrimSpace(app.Freelancer.FirstName+" "+app.Freelancer.LastName), quest.Title),
			})
		}
	}

	item := s.applicationItem(app, quest)
	res := &questboarddto.GetApplicationResponse{ApplicationItem: item}
	if isApplicant {
		res.QuestProcess = loadQuestProcess(s.questRepo, quest.ID, app)
	}
	return res, nil
}

// ============ 2c. REVISE (Applicant) ============
func (s *questApplicationService) ReviseApplication(userID, questID, applicationID string, req questboarddto.ReviseApplicationBody) (*questboarddto.ReviseApplicationResponse, error) {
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
	app, err := s.appRepo.FindByID(aUUID)
	if err != nil || app == nil || app.QuestID != qUUID {
		return nil, apperrors.ErrApplicationNotFound
	}
	if app.FreelancerID != userUUID {
		return nil, apperrors.ErrNotApplicationOwner
	}
	switch app.Status {
	case models.ApplicationPending, models.ApplicationUnderReview, models.ApplicationShortlisted:
	default:
		return nil, apperrors.ErrApplicationNotEditable
	}

	if req.CommitmentAccepted != nil {
		if !*req.CommitmentAccepted {
			return nil, apperrors.ErrCommitmentRequired
		}
		app.CommitmentAccepted = true
	}
	if req.CoverLetter != nil {
		app.CoverLetter = strings.TrimSpace(*req.CoverLetter)
	}
	if req.ProposedBudget != nil {
		proposedPaise := quest.BudgetMinor
		if *req.ProposedBudget > 0 {
			proposedPaise = utils.RupeesToPaise(*req.ProposedBudget)
		}
		if proposedPaise > quest.BudgetMinor {
			return nil, apperrors.ErrProposedBudgetExceedsQuest
		}
		app.ProposedBudget = proposedPaise
	}
	if req.Currency != nil {
		currency := strings.TrimSpace(*req.Currency)
		if currency == "" {
			currency = "INR"
		}
		app.Currency = currency
	}
	if req.EstimatedDuration != nil {
		app.EstimatedDuration = strings.TrimSpace(*req.EstimatedDuration)
	}
	if req.Availability != nil {
		availability, err := normalizeApplicationAvailability(*req.Availability)
		if err != nil {
			return nil, err
		}
		app.Availability = availability
	}
	if req.HighlightedSkills != nil {
		app.HighlightedSkills = pq.StringArray(cleanSkills(*req.HighlightedSkills))
	}
	if req.PaymentType != nil {
		paymentType, err := normalizePaymentType(*req.PaymentType)
		if err != nil {
			return nil, err
		}
		app.PaymentType = paymentType
	}
	if req.AdvancePercentage != nil {
		app.AdvancePercentage = *req.AdvancePercentage
	}
	if app.PaymentType == "" {
		app.PaymentType = models.PaymentTypeMilestoneWise
	}
	if err := validatePaymentTerms(app.PaymentType, app.AdvancePercentage); err != nil {
		return nil, err
	}

	if err := s.appRepo.Update(app); err != nil {
		return nil, fmt.Errorf("failed to revise application: %w", err)
	}

	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     qUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityApplicationRevised,
		Title:       "Application revised",
		Description: fmt.Sprintf("%s updated their application for %s", strings.TrimSpace(app.Freelancer.FirstName+" "+app.Freelancer.LastName), quest.Title),
	})

	item := s.applicationItem(app, quest)
	return &questboarddto.ReviseApplicationResponse{
		ApplicationItem: item,
		Message:         "Application updated successfully",
	}, nil
}

// ============ 2d. SHORTLIST TOGGLE (Client) ============
func (s *questApplicationService) ShortlistApplication(userID, questID, applicationID string) (*questboarddto.ShortlistApplicationResponse, error) {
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

	var shortlisted bool
	now := time.Now()
	switch app.Status {
	case models.ApplicationPending, models.ApplicationUnderReview:
		app.Status = models.ApplicationShortlisted
		app.ShortlistedAt = &now
		shortlisted = true
	case models.ApplicationShortlisted:
		app.Status = models.ApplicationUnderReview
		app.ShortlistedAt = nil
		shortlisted = false
	default:
		return nil, apperrors.ErrApplicationNotShortlistable
	}
	if app.ViewedAt == nil {
		app.ViewedAt = &now
	}
	if err := s.appRepo.Update(app); err != nil {
		return nil, fmt.Errorf("failed to update shortlist: %w", err)
	}

	action := models.ActivityApplicationShortlisted
	title := "Application shortlisted"
	message := "Application shortlisted"
	if !shortlisted {
		action = models.ActivityApplicationUnshortlisted
		title = "Application removed from shortlist"
		message = "Application removed from shortlist"
	}
	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     qUUID,
		ActorID:     userUUID,
		ActionType:  action,
		Title:       title,
		Description: fmt.Sprintf("%s's application for %s", strings.TrimSpace(app.Freelancer.FirstName+" "+app.Freelancer.LastName), quest.Title),
	})

	return &questboarddto.ShortlistApplicationResponse{
		ApplicationID: app.ID.String(),
		Status:        string(app.Status),
		Shortlisted:   shortlisted,
		ShortlistedAt: app.ShortlistedAt,
		Message:       message,
	}, nil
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
		switch app.Status {
		case models.ApplicationPending, models.ApplicationUnderReview, models.ApplicationShortlisted:
		default:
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

		// Auto-reject other open applications
		otherApps = make([]models.QuestApplication, 0)
		for _, status := range []models.ApplicationStatus{models.ApplicationPending, models.ApplicationUnderReview, models.ApplicationShortlisted} {
			appsForStatus, _ := appRepo.ListByQuestID(qUUID, string(status))
			for i := range appsForStatus {
				if appsForStatus[i].ID == app.ID {
					continue
				}
				appsForStatus[i].Status = models.ApplicationRejected
				appsForStatus[i].RejectedAt = &now
				appsForStatus[i].RejectReason = "Another applicant was selected"
				otherApps = append(otherApps, appsForStatus[i])
			}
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
	switch app.Status {
	case models.ApplicationPending, models.ApplicationUnderReview, models.ApplicationShortlisted:
	default:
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
	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     qUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityApplicationRejected,
		Title:       "Application rejected",
		Description: fmt.Sprintf("%s's application for %s", strings.TrimSpace(app.Freelancer.FirstName+" "+app.Freelancer.LastName), quest.Title),
	})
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
	switch app.Status {
	case models.ApplicationPending, models.ApplicationUnderReview, models.ApplicationShortlisted:
	default:
		return nil, apperrors.ErrApplicationNotPending
	}

	now := time.Now()
	app.Status = models.ApplicationWithdrawn
	app.WithdrawnAt = &now

	if err := s.appRepo.Update(app); err != nil {
		return nil, fmt.Errorf("failed to withdraw: %w", err)
	}
	closeTemporaryChatsForApplication(app.ID)
	quest, _ := s.questRepo.FindByID(qUUID)
	questTitle := ""
	if quest != nil {
		questTitle = quest.Title
	}
	_ = s.questRepo.CreateQuestActivity(&models.QuestActivity{
		QuestID:     qUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityApplicationWithdrawn,
		Title:       "Application withdrawn",
		Description: fmt.Sprintf("%s withdrew an application for %s", strings.TrimSpace(app.Freelancer.FirstName+" "+app.Freelancer.LastName), questTitle),
	})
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
		var chatChannelID *string
		if channelID, err := s.questRepo.FindChatChannelIDByQuestID(q.ID); err == nil && channelID != nil {
			value := channelID.String()
			chatChannelID = &value
		}
		var acceptedAt *time.Time
		if acceptedApps, err := s.appRepo.ListByQuestID(q.ID, string(models.ApplicationAccepted)); err == nil && len(acceptedApps) > 0 {
			acceptedAt = acceptedApps[0].AcceptedAt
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
			ChatChannelID:  chatChannelID,
			MilestoneCount: len(q.Milestones),
			AcceptedAt:     acceptedAt,
		}
	}

	return &questboarddto.MyWorkResponse{Quests: items, Total: len(items)}, nil
}
