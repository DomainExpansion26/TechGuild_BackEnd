package dto

import "time"

// ============ Apply / Bid ============

type ApplyQuestBody struct {
	CoverLetter        string   `json:"cover_letter,omitempty" maxLength:"5000" doc:"Optional. Empty is allowed for 1-click apply." example:"I have 5+ years in UI/UX and shipped multiple FinTech dashboards."`
	ProposedBudget     float64  `json:"proposed_budget,omitempty" minimum:"0" doc:"Amount in rupees (major units). 72000 = ₹72,000.00 INR. NOT paise. Omit or send 0 to accept the full quest budget." example:"72000"`
	Currency           string   `json:"currency,omitempty" maxLength:"10" example:"INR"`
	EstimatedDuration  string   `json:"estimated_duration,omitempty" maxLength:"100" example:"18 days"`
	Availability       string   `json:"availability,omitempty" example:"Available now" doc:"Applicant availability: Available now, Within 7 days, or Within 14 days. Also accepts available_now, within_7_days, or within_14_days. Defaults to Available now when omitted."`
	PartyID            string   `json:"party_id,omitempty" maxLength:"36" doc:"Optional: apply as agency (party UUID). Omit for individual."`
	HighlightedSkills  []string `json:"highlighted_skills,omitempty" maxItems:"20" maxLength:"100" example:"[\"Figma\", \"React\"]"`
	PaymentType        string   `json:"payment_type,omitempty" enum:"milestone_wise,advance_plus_completion" default:"milestone_wise" example:"milestone_wise"`
	AdvancePercentage  int      `json:"advance_percentage,omitempty" minimum:"0" maximum:"100" example:"20"`
	CommitmentAccepted bool     `json:"commitment_accepted" required:"true" doc:"Applicant must accept the commitment terms before applying." example:"true"`
}

type ApplyQuestInput struct {
	ID   string         `path:"id" format:"uuid" doc:"Quest UUID"`
	Body ApplyQuestBody `json:"body"`
}

type ApplyQuestResponse struct {
	ApplicationID         string    `json:"application_id"`
	QuestID               string    `json:"quest_id"`
	Status                string    `json:"status"`
	ProposedBudgetINR     float64   `json:"proposed_budget_inr" example:"72000" doc:"Amount in rupees (major units). 72000 = ₹72,000.00 INR. NOT paise."`
	EstimatedNetPayoutINR float64   `json:"estimated_net_payout_inr" example:"68400" doc:"Amount in rupees (major units). 68400 = ₹68,400.00 INR. NOT paise. After 5% freelancer platform fee"`
	Availability          string    `json:"availability" example:"Available now"`
	CreatedAt             time.Time `json:"created_at"`
	SubmittedAt           time.Time `json:"submitted_at"`
	Message               string    `json:"message"`
}

type ApplyQuestOutput struct {
	Status int `json:"-" huma:"status:201"`
	Body   ApplyQuestResponse
}

// ============ List Applications (Client view) ============

type ApplicationNextStep struct {
	Key                  string `json:"key"`
	Title                string `json:"title"`
	Message              string `json:"message"`
	PrimaryAction        string `json:"primary_action,omitempty"`
	PrimaryActionLabel   string `json:"primary_action_label,omitempty"`
	SecondaryAction      string `json:"secondary_action,omitempty"`
	SecondaryActionLabel string `json:"secondary_action_label,omitempty"`
}

type ListApplicationsInput struct {
	ID     string `path:"id" format:"uuid" doc:"Quest UUID"`
	Status string `query:"status" maxLength:"50" doc:"Filter by status (pending, under_review, shortlisted, accepted, rejected, withdrawn)"`
	Search string `query:"search" maxLength:"200" doc:"Case-insensitive search on applicant name, email, cover letter, or highlighted skills"`
	Page   int    `query:"page" default:"1" minimum:"1"`
	Limit  int    `query:"limit" default:"20" minimum:"1" maximum:"100"`
}

type ApplicationItem struct {
	ID                        string               `json:"id"`
	QuestID                   string               `json:"quest_id,omitempty"`
	QuestTitle                string               `json:"quest_title,omitempty"`
	FreelancerID              string               `json:"freelancer_id"`
	FreelancerName            string               `json:"freelancer_name"`
	FreelancerRank            string               `json:"freelancer_rank"`
	FreelancerEmail           string               `json:"freelancer_email,omitempty"`
	FreelancerPhone           string               `json:"freelancer_phone,omitempty"`
	FreelancerAvatarURL       string               `json:"freelancer_avatar_url,omitempty"`
	FreelancerBio             string               `json:"freelancer_bio,omitempty"`
	FreelancerHeadline        string               `json:"freelancer_headline,omitempty"`
	FreelancerLocation        string               `json:"freelancer_location,omitempty"`
	FreelancerCountry         string               `json:"freelancer_country,omitempty"`
	FreelancerCity            string               `json:"freelancer_city,omitempty"`
	FreelancerExperienceLevel string               `json:"freelancer_experience_level,omitempty"`
	FreelancerAvailability    string               `json:"freelancer_availability,omitempty"`
	FreelancerSkills          []string             `json:"freelancer_skills,omitempty"`
	FreelancerRating          float64              `json:"freelancer_rating"`
	FreelancerReviewsCount    int                  `json:"freelancer_reviews_count"`
	FreelancerCompletedQuests int                  `json:"freelancer_completed_quests"`
	FreelancerVerified        bool                 `json:"freelancer_verified"`
	Email                     string               `json:"email,omitempty"`
	Phone                     string               `json:"phone,omitempty"`
	AvatarURL                 string               `json:"avatar_url,omitempty"`
	Bio                       string               `json:"bio,omitempty"`
	Headline                  string               `json:"headline,omitempty"`
	Location                  string               `json:"location,omitempty"`
	Country                   string               `json:"country,omitempty"`
	City                      string               `json:"city,omitempty"`
	ExperienceLevel           string               `json:"experience_level,omitempty"`
	Availability              string               `json:"availability,omitempty" example:"Available now" doc:"Applicant-provided availability: Available now, Within 7 days, or Within 14 days."`
	Skills                    []string             `json:"skills,omitempty"`
	Rating                    float64              `json:"rating"`
	ReviewsCount              int                  `json:"reviews_count"`
	CompletedQuests           int                  `json:"completed_quests"`
	Verified                  bool                 `json:"verified"`
	PartyID                   *string              `json:"party_id,omitempty"`
	PartyName                 *string              `json:"party_name,omitempty"`
	IsAgency                  bool                 `json:"is_agency"`
	CoverLetter               string               `json:"cover_letter"`
	ProposedBudgetINR         float64              `json:"proposed_budget_inr" example:"72000" doc:"Amount in rupees (major units). 72000 = ₹72,000.00 INR. NOT paise."`
	Currency                  string               `json:"currency"`
	EstimatedDuration         string               `json:"estimated_duration"`
	HighlightedSkills         []string             `json:"highlighted_skills"`
	PaymentType               string               `json:"payment_type"`
	AdvancePercentage         int                  `json:"advance_percentage"`
	CommitmentAccepted        bool                 `json:"commitment_accepted"`
	Status                    string               `json:"status"`
	SubmittedAt               time.Time            `json:"submitted_at"`
	ViewedAt                  *time.Time           `json:"viewed_at,omitempty"`
	ShortlistedAt             *time.Time           `json:"shortlisted_at,omitempty"`
	AcceptedAt                *time.Time           `json:"accepted_at,omitempty"`
	RejectedAt                *time.Time           `json:"rejected_at,omitempty"`
	WithdrawnAt               *time.Time           `json:"withdrawn_at,omitempty"`
	RejectReason              string               `json:"reject_reason,omitempty"`
	NextStep                  *ApplicationNextStep `json:"next_step,omitempty"`
	CreatedAt                 time.Time            `json:"created_at"`
	UpdatedAt                 time.Time            `json:"updated_at"`
}

type ListApplicationsResponse struct {
	Applications []ApplicationItem `json:"applications"`
	Total        int               `json:"total"`
	Page         int               `json:"page"`
	Limit        int               `json:"limit"`
}

type ListApplicationsOutput struct {
	Body ListApplicationsResponse
}

// ============ Get Application Detail ============

type GetApplicationInput struct {
	ID            string `path:"id" format:"uuid" doc:"Quest UUID"`
	ApplicationID string `path:"application_id" format:"uuid" doc:"Application UUID"`
}

type GetApplicationResponse struct {
	ApplicationItem
	QuestProcess *QuestProcessResponse `json:"quest_process,omitempty"`
}

type GetApplicationOutput struct {
	Body GetApplicationResponse
}

// ============ Revise Application (Applicant) ============

type ReviseApplicationBody struct {
	CoverLetter        *string   `json:"cover_letter,omitempty" maxLength:"5000"`
	ProposedBudget     *float64  `json:"proposed_budget,omitempty" minimum:"0" doc:"Amount in rupees (major units). NOT paise."`
	Currency           *string   `json:"currency,omitempty" maxLength:"10"`
	EstimatedDuration  *string   `json:"estimated_duration,omitempty" maxLength:"100"`
	Availability       *string   `json:"availability,omitempty" example:"Within 7 days" doc:"Applicant availability: Available now, Within 7 days, or Within 14 days. Also accepts available_now, within_7_days, or within_14_days."`
	HighlightedSkills  *[]string `json:"highlighted_skills,omitempty" maxItems:"20" maxLength:"100"`
	PaymentType        *string   `json:"payment_type,omitempty" enum:"milestone_wise,advance_plus_completion"`
	AdvancePercentage  *int      `json:"advance_percentage,omitempty" minimum:"0" maximum:"100"`
	CommitmentAccepted *bool     `json:"commitment_accepted,omitempty" doc:"Must be true when supplied."`
}

type ReviseApplicationInput struct {
	ID            string                `path:"id" format:"uuid" doc:"Quest UUID"`
	ApplicationID string                `path:"application_id" format:"uuid" doc:"Application UUID"`
	Body          ReviseApplicationBody `json:"body"`
}

type ReviseApplicationResponse struct {
	ApplicationItem
	Message string `json:"message"`
}

type ReviseApplicationOutput struct {
	Body ReviseApplicationResponse
}

// ============ Shortlist Application (Client) ============

type ShortlistApplicationInput struct {
	ID            string `path:"id" format:"uuid" doc:"Quest UUID"`
	ApplicationID string `path:"application_id" format:"uuid" doc:"Application UUID"`
}

type ShortlistApplicationResponse struct {
	ApplicationID string     `json:"application_id"`
	Status        string     `json:"status"`
	Shortlisted   bool       `json:"shortlisted"`
	ShortlistedAt *time.Time `json:"shortlisted_at,omitempty"`
	Message       string     `json:"message"`
}

type ShortlistApplicationOutput struct {
	Body ShortlistApplicationResponse
}

// ============ Accept Application (Client picks winner) ============

type AcceptApplicationInput struct {
	ID            string `path:"id" format:"uuid" doc:"Quest UUID"`
	ApplicationID string `path:"application_id" format:"uuid" doc:"Application UUID"`
}

type AcceptApplicationResponse struct {
	ApplicationID     string    `json:"application_id"`
	QuestID           string    `json:"quest_id"`
	FreelancerID      string    `json:"freelancer_id"`
	FreelancerName    string    `json:"freelancer_name"`
	PartyID           *string   `json:"party_id,omitempty"`
	PartyName         *string   `json:"party_name,omitempty"`
	IsAgency          bool      `json:"is_agency"`
	ApplicationStatus string    `json:"application_status"`
	QuestStatus       string    `json:"quest_status"`
	ChatChannelID     string    `json:"chat_channel_id"`
	AutoRejectedCount int       `json:"auto_rejected_count"`
	AcceptedAt        time.Time `json:"accepted_at"`
	Message           string    `json:"message"`
}

type AcceptApplicationOutput struct {
	Status int `json:"-" huma:"status:200"`
	Body   AcceptApplicationResponse
}

// ============ Reject Application ============

type RejectApplicationBody struct {
	Reason string `json:"reason,omitempty" maxLength:"1000" example:"Looking for more React experience"`
}

type RejectApplicationInput struct {
	ID            string                `path:"id" format:"uuid"`
	ApplicationID string                `path:"application_id" format:"uuid"`
	Body          RejectApplicationBody `json:"body,omitempty"`
}

type RejectApplicationResponse struct {
	ApplicationID string `json:"application_id"`
	Status        string `json:"status"`
	Message       string `json:"message"`
}

type RejectApplicationOutput struct {
	Body RejectApplicationResponse
}

// ============ Withdraw Application (Freelancer) ============

type WithdrawApplicationInput struct {
	ID            string `path:"id" format:"uuid"`
	ApplicationID string `path:"application_id" format:"uuid"`
}

type WithdrawApplicationResponse struct {
	ApplicationID string `json:"application_id"`
	Status        string `json:"status"`
	Message       string `json:"message"`
}

type WithdrawApplicationOutput struct {
	Body WithdrawApplicationResponse
}

// ============ My Work (Freelancer task-management) ============

type MyWorkInput struct {
	Status string `query:"status" maxLength:"50" doc:"Filter by quest status (default: in_progress)"`
}

type MyWorkItem struct {
	QuestID        string     `json:"quest_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Category       string     `json:"category"`
	BudgetINR      float64    `json:"budget_inr" example:"75000" doc:"Amount in rupees (major units). 75000 = ₹75,000.00 INR. NOT paise."`
	Status         string     `json:"status"`
	ClientID       string     `json:"client_id"`
	ClientName     string     `json:"client_name"`
	IsAgency       bool       `json:"is_agency"`
	ChatChannelID  *string    `json:"chat_channel_id,omitempty"`
	MilestoneCount int        `json:"milestone_count"`
	AcceptedAt     *time.Time `json:"accepted_at,omitempty"`
}

type MyWorkResponse struct {
	Quests []MyWorkItem `json:"quests"`
	Total  int          `json:"total"`
}

type MyWorkOutput struct {
	Body MyWorkResponse
}
