package dto

import (
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// ============================================================
// Solo Freelancer Task Management (TMD)
// Phase 1: Dashboard & Activity
// ============================================================

// ---------- 1. Summary ----------

type FreelancerTMDSummaryInput struct {
	QuestID string `query:"quest_id" maxLength:"36" doc:"Optional Quest ID to scope milestone/task counts to one solo quest"`
}

type FreelancerTMDMilestoneCounts struct {
	Total      int `json:"total"`
	Completed  int `json:"completed"`
	InProgress int `json:"in_progress"`
	Pending    int `json:"pending"`
}

type FreelancerTMDTaskCounts struct {
	Total      int `json:"total"`
	ToDo       int `json:"todo"`
	InProgress int `json:"in_progress"`
	Completed  int `json:"completed"`
}

type FreelancerTMDSummaryResponse struct {
	ActiveQuests           int                          `json:"active_quests"`
	Milestones             FreelancerTMDMilestoneCounts `json:"milestones"`
	Tasks                  FreelancerTMDTaskCounts      `json:"tasks"`
	PendingReviews         int                          `json:"pending_reviews"`
	EarningsThisMonthMinor int64                        `json:"earnings_this_month_minor" example:"7500000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
	EarningsThisMonth      float64                      `json:"earnings_this_month" example:"75000" doc:"Amount in rupees (major units). 75000 = ₹75,000.00 INR. NOT paise."`
}

type FreelancerTMDSummaryOutput struct {
	Body FreelancerTMDSummaryResponse
}

// ---------- 2. Active quests (banner + dropdown switcher) ----------

// FreelancerTMDActiveQuestsInput drives the Multi-Quest Table (My Quest view).
// status buckets: active = in_progress, completed = completed, closed =
// closed/cancelled, all = every solo quest.
type FreelancerTMDActiveQuestsInput struct {
	Status string `query:"status" default:"active" enum:"active,completed,closed,all" doc:"Quest lifecycle bucket"`
	Sort   string `query:"sort" default:"default" enum:"default,due_soon,priority" doc:"Row ordering: created_at DESC, nearest end date first, or high-medium-low priority"`
	Page   int    `query:"page" default:"1" minimum:"1"`
	Limit  int    `query:"limit" default:"20" minimum:"1" maximum:"100"`
}

// FreelancerActiveQuestItem is the shared quest card used by the Multi-Quest
// Table and the per-quest dashboard header. client_verified reports whether the
// client's KYC record is approved; has_milestones lets the table render
// "+ Create Milestones" vs "View Milestones" without an extra call.
type FreelancerActiveQuestItem struct {
	ID                  string  `json:"id"`
	Title               string  `json:"title"`
	ClientName          string  `json:"client_name"`
	ClientVerified      bool    `json:"client_verified"`
	Priority            string  `json:"priority" enum:"low,medium,high"`
	Status              string  `json:"status"`
	StartedOn           *string `json:"started_on,omitempty" format:"date"`
	EndsOn              *string `json:"ends_on,omitempty" format:"date"`
	MilestonesCompleted int     `json:"milestones_completed"`
	MilestonesTotal     int     `json:"milestones_total"`
	HasMilestones       bool    `json:"has_milestones"`
	ProgressPercent     int     `json:"progress_percent"`
	DaysLeft            int     `json:"days_left"`
}

type FreelancerTMDActiveQuestsResponse struct {
	Total  int                         `json:"total"`
	Page   int                         `json:"page"`
	Limit  int                         `json:"limit"`
	Quests []FreelancerActiveQuestItem `json:"quests"`
}

type FreelancerTMDActiveQuestsOutput struct {
	Body FreelancerTMDActiveQuestsResponse
}

// ---------- 3. Per-quest dashboard (donut + activity preview) ----------

type FreelancerTMDDashboardInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
}

type FreelancerTMDMilestonesOverview struct {
	Completed     int `json:"completed"`
	InProgress    int `json:"in_progress"`
	Pending       int `json:"pending"`
	CompletedPct  int `json:"completed_pct"`
	InProgressPct int `json:"in_progress_pct"`
	PendingPct    int `json:"pending_pct"`
}

// FreelancerActivityItem is the cross-quest activity feed row.
type FreelancerActivityItem struct {
	ID         string    `json:"id"`
	QuestID    string    `json:"quest_id"`
	QuestTitle string    `json:"quest_title"`
	Type       string    `json:"type"`
	Title      string    `json:"title"`
	CreatedAt  time.Time `json:"created_at"`
}

type FreelancerTMDDashboardResponse struct {
	Quest              FreelancerActiveQuestItem       `json:"quest"`
	MilestonesOverview FreelancerTMDMilestonesOverview `json:"milestones_overview"`
	RecentActivities   []FreelancerActivityItem        `json:"recent_activities"`
}

type FreelancerTMDDashboardOutput struct {
	Body FreelancerTMDDashboardResponse
}

// ---------- 4. Cross-quest activity feed ----------

type FreelancerTMDActivitiesInput struct {
	Days  int `query:"days" default:"7" minimum:"1" maximum:"90" doc:"Trailing window in days"`
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"100" doc:"Maximum items"`
}

type FreelancerTMDActivitiesResponse struct {
	Activities []FreelancerActivityItem `json:"activities"`
}

type FreelancerTMDActivitiesOutput struct {
	Body FreelancerTMDActivitiesResponse
}

// ============================================================
// Solo Freelancer TMD
// Phase 2: Deliverable Verification, Export Library & Work Submission
// ============================================================

// ---------- 5. Verify deliverable (multipart) ----------

type FreelancerTMDVerifyForm struct {
	File huma.FormFile `form:"file" required:"true" doc:"Deliverable: xlsx, docx, pdf, zip, or image (max 10 MiB)"`
}

type FreelancerTMDVerifyInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
	RawBody     huma.MultipartFormFiles[FreelancerTMDVerifyForm]
}

type FreelancerTMDVerifyResponse struct {
	MilestoneID      string   `json:"milestone_id"`
	CompletedPercent int      `json:"completed_percent"`
	PendingPercent   int      `json:"pending_percent"`
	CompletedItems   []string `json:"completed_items"`
	PendingItems     []string `json:"pending_items"`
	TempUploadURL    string   `json:"temp_upload_url"`
}

type FreelancerTMDVerifyOutput struct {
	Body FreelancerTMDVerifyResponse
}

// ---------- 6. Export package ----------

type FreelancerTMDExportPackageBody struct {
	FileName            string   `json:"file_name" required:"true" minLength:"1" maxLength:"255" example:"milestone-1-deliverable.zip"`
	TempUploadURL       string   `json:"temp_upload_url" required:"true" minLength:"1" example:"https://res.cloudinary.com/techguild/raw/upload/milestone-1-deliverable.zip"`
	VerificationPercent int      `json:"verification_percent" minimum:"0" maximum:"100" example:"80"`
	CompletedItems      []string `json:"completed_items,omitempty"`
	PendingItems        []string `json:"pending_items,omitempty"`
}

type FreelancerTMDExportPackageInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
	Body        FreelancerTMDExportPackageBody
}

type FreelancerTMDExportPackageItem struct {
	ID                  string    `json:"id"`
	QuestID             string    `json:"quest_id"`
	MilestoneID         string    `json:"milestone_id"`
	FileName            string    `json:"file_name"`
	StorageURL          string    `json:"storage_url"`
	VerificationPercent int       `json:"verification_percent"`
	CompletedItems      []string  `json:"completed_items"`
	PendingItems        []string  `json:"pending_items"`
	Status              string    `json:"status" enum:"ready_to_upload,used,expired"`
	ExpiresAt           time.Time `json:"expires_at"`
	CreatedAt           time.Time `json:"created_at"`
}

type FreelancerTMDExportPackageOutput struct {
	Status int `json:"-" huma:"status:201"`
	Body   FreelancerTMDExportPackageItem
}

// ---------- 7. Export library listing ----------

type FreelancerTMDExportedPackagesInput struct {
	Status string `query:"status" default:"all" enum:"all,ready_to_upload,used,expired" doc:"Filter by package status"`
	Page   int    `query:"page" default:"1" minimum:"1"`
	Limit  int    `query:"limit" default:"20" minimum:"1" maximum:"100"`
}

type FreelancerTMDExportedPackagesResponse struct {
	Packages []FreelancerTMDExportPackageItem `json:"packages"`
	Total    int                              `json:"total"`
	Page     int                              `json:"page"`
	Limit    int                              `json:"limit"`
}

type FreelancerTMDExportedPackagesOutput struct {
	Body FreelancerTMDExportedPackagesResponse
}

// ---------- 8. Submit work ----------

type FreelancerTMDSubmitWorkBody struct {
	PackageID    *string  `json:"package_id,omitempty" format:"uuid" doc:"Optional export package to attach"`
	ExternalLink *string  `json:"external_link,omitempty" maxLength:"2048" doc:"Optional external deliverable link"`
	MediaURLs    []string `json:"media_urls,omitempty" maxItems:"10" doc:"Optional media URLs to attach as deliverables"`
}

type FreelancerTMDSubmitWorkInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
	Body        FreelancerTMDSubmitWorkBody
}

type FreelancerTMDSubmitWorkResponse struct {
	MilestoneID    string   `json:"milestone_id"`
	Status         string   `json:"status"`
	Message        string   `json:"message"`
	PackageID      string   `json:"package_id,omitempty"`
	DeliverableIDs []string `json:"deliverable_ids"`
}

type FreelancerTMDSubmitWorkOutput struct {
	Body FreelancerTMDSubmitWorkResponse
}
