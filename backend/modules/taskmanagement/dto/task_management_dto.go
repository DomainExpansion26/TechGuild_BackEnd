package dto

import "time"

// FreelancerSummary provides client-facing details of the assigned talent.
type FreelancerSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url,omitempty"`
	Role      string `json:"role,omitempty"`
}

// ---------- 1. Metrics ----------

type TaskManagementMetricsInput struct {
	QuestID string `query:"quest_id" maxLength:"36" doc:"Optional Quest ID to scope task and deadline counts"`
}

// TaskManagementMetricsResponse powers the five KPI cards. milestones and tasks
// are the aggregate totals; the remaining fields are retained for existing
// consumers.
type TaskManagementMetricsResponse struct {
	ActiveQuests      int `json:"active_quests"`
	Milestones        int `json:"milestones"`
	Tasks             int `json:"tasks"`
	PendingReviews    int `json:"pending_reviews"`
	TasksInProgress   int `json:"tasks_in_progress"`
	UpcomingDeadlines int `json:"upcoming_deadlines"`
	CompletedQuests   int `json:"completed_quests"`
}

type TaskManagementMetricsOutput struct {
	Body TaskManagementMetricsResponse
}

// ---------- 2. Active Quests List (Switcher / Banner) ----------

// GetActiveQuestsInput drives the single-quest card and the Multi-Quest Table.
// status buckets: active = in_progress, completed = completed, closed =
// closed/cancelled, all = every quest.
type GetActiveQuestsInput struct {
	Status string `query:"status" default:"active" enum:"active,completed,closed,all" doc:"Quest lifecycle bucket"`
	Sort   string `query:"sort" default:"default" enum:"default,due_soon,priority" doc:"Row ordering: created_at DESC, nearest end date first, or high-medium-low priority"`
}

// ActiveQuestSummaryItem is the Multi-Quest Table row. The canonical fields
// (quest_id, priority, dates, progress_percent, milestones, assignee) drive the
// client TMD screens; the legacy fields below are retained for compatibility.
type ActiveQuestSummaryItem struct {
	QuestID             string  `json:"quest_id"`
	Title               string  `json:"title"`
	Priority            string  `json:"priority" enum:"low,medium,high"`
	StartsOn            *string `json:"starts_on,omitempty" format:"date"`
	EndsOn              *string `json:"ends_on,omitempty" format:"date"`
	DaysLeft            int     `json:"days_left"`
	ProgressPercent     int     `json:"progress_percent"`
	MilestonesCompleted int     `json:"milestones_completed"`
	MilestonesTotal     int     `json:"milestones_total"`
	Status              string  `json:"status"`
	AssigneeName        string  `json:"assignee_name"`
	AssigneeType        string  `json:"assignee_type" enum:"individual,party"`
	AssigneeVerified    bool    `json:"assignee_verified"`

	// Legacy fields (single-quest card).
	ID         string             `json:"id"`
	Category   string             `json:"category"`
	Budget     float64            `json:"budget" example:"10000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	Currency   string             `json:"currency"`
	Freelancer *FreelancerSummary `json:"freelancer,omitempty"`
	Progress   int                `json:"progress"`
}

type ActiveQuestsListResponse struct {
	TotalActive int                      `json:"total_active"`
	Quests      []ActiveQuestSummaryItem `json:"quests"`
}

type ActiveQuestsListOutput struct {
	Body ActiveQuestsListResponse
}

// ---------- 3. Quest Dashboard Overview & Donut Chart ----------

type GetQuestDashboardInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
}

type QuestDashboardOverview struct {
	ID               string             `json:"id"`
	Title            string             `json:"title"`
	Category         string             `json:"category"`
	Budget           float64            `json:"budget" example:"10000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	Currency         string             `json:"currency"`
	Status           string             `json:"status"`
	Priority         string             `json:"priority" enum:"low,medium,high"`
	StartsOn         *string            `json:"starts_on,omitempty" format:"date"`
	EndsOn           *string            `json:"ends_on,omitempty" format:"date"`
	DaysLeft         int                `json:"days_left"`
	ProgressPercent  int                `json:"progress_percent"`
	AssigneeName     string             `json:"assignee_name"`
	AssigneeType     string             `json:"assignee_type" enum:"individual,party"`
	AssigneeVerified bool               `json:"assignee_verified"`
	Freelancer       *FreelancerSummary `json:"freelancer,omitempty"`
	CurrentStep      int                `json:"current_step"`
	HasTasksCreated  bool               `json:"has_tasks_created"`
	CanApproveQuest  bool               `json:"can_approve_quest"`
	OverallProgress  int                `json:"overall_progress"`
}

type MilestonesOverviewStats struct {
	CompletionPercentage int `json:"completion_percentage"`
	TotalMilestones      int `json:"total_milestones"`
	CompletedMilestones  int `json:"completed_milestones"`
	InProgressMilestones int `json:"in_progress_milestones"`
	PendingMilestones    int `json:"pending_milestones"`
	CompletedPercentage  int `json:"completed_percentage"`
	InProgressPercentage int `json:"in_progress_percentage"`
	PendingPercentage    int `json:"pending_percentage"`
}

// QuestDashboardBannerState gives the UI deterministic flags to choose exactly
// one banner/empty-state without recomputing milestone states client-side.
type QuestDashboardBannerState struct {
	AwaitingFreelancerMilestones bool `json:"awaiting_freelancer_milestones"`
	MilestonesSubmittedForReview bool `json:"milestones_submitted_for_review"`
	ApprovedTrackProgress        bool `json:"approved_track_progress"`
}

type RecentActivityItem struct {
	ID          string    `json:"id"`
	ActionType  string    `json:"action_type"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
}

type QuestDashboardResponse struct {
	Quest                   QuestDashboardOverview    `json:"quest"`
	MilestonesOverview      MilestonesOverviewStats   `json:"milestones_overview"`
	UIBannerState           QuestDashboardBannerState `json:"ui_banner_state"`
	RecentActivitiesPreview []RecentActivityItem      `json:"recent_activities_preview"`
}

type QuestDashboardOutput struct {
	Body QuestDashboardResponse
}

// ---------- 4. Milestones Table ----------

type GetQuestMilestonesTableInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
}

type QuestMilestoneRowItem struct {
	SlNo            int     `json:"sl_no"`
	MilestoneID     string  `json:"milestone_id"`
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Title           string  `json:"title"`
	Description     string  `json:"description,omitempty"`
	TaskCount       int     `json:"task_count"`
	TasksTotal      int     `json:"tasks_total"`
	TasksCompleted  int     `json:"tasks_completed"`
	Progress        int     `json:"progress"`
	ProgressPercent int     `json:"progress_percent"`
	StartDate       *string `json:"start_date,omitempty"`
	DueDate         *string `json:"due_date,omitempty"`
	DueDays         int     `json:"due_days"`
	Amount          float64 `json:"amount" example:"10000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	AmountMinor     int64   `json:"amount_minor" example:"1000000" doc:"Amount in paise (minor units). 1000000 = ₹10,000.00 INR"`
	Currency        string  `json:"currency"`
	Status          string  `json:"status"`
	OrderIndex      int     `json:"order_index"`
	HasAttachments  bool    `json:"has_attachments"`

	// Action eligibility flags for the milestones table buttons.
	CanApproveRoadmap     bool `json:"can_approve_roadmap"`
	CanCancelApproval     bool `json:"can_cancel_approval"`
	CanRequestRevision    bool `json:"can_request_revision"`
	CanReleaseDeliverable bool `json:"can_release_deliverable"`
}

type QuestMilestonesTableResponse struct {
	Milestones  []QuestMilestoneRowItem `json:"milestones"`
	TotalAmount float64                 `json:"total_amount" example:"30000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	Currency    string                  `json:"currency"`
}

type QuestMilestonesTableOutput struct {
	Body QuestMilestonesTableResponse
}

// ---------- 5. Add Milestone Modal ----------

type AddMilestoneRequestBody struct {
	Title       string     `json:"title" required:"true" minLength:"2" maxLength:"255" example:"Responsive Design & Mobile Optimization"`
	Description string     `json:"description,omitempty" maxLength:"5000" example:"Complete responsive layouts for tablet and mobile."`
	Amount      float64    `json:"amount" required:"true" minimum:"0.01" example:"10000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	StartDate   *time.Time `json:"start_date,omitempty"`
	DueDate     *time.Time `json:"due_date,omitempty"`
	DueDays     int        `json:"due_days,omitempty" minimum:"1" example:"7"`
}

type AddMilestoneInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
	Body    AddMilestoneRequestBody
}

type AddMilestoneResponse struct {
	Message        string                `json:"message"`
	Milestone      QuestMilestoneRowItem `json:"milestone"`
	NewTotalBudget float64               `json:"new_total_budget" example:"40000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
}

type AddMilestoneOutput struct {
	Status int `json:"-" huma:"status:201"`
	Body   AddMilestoneResponse
}

// ---------- 6. Delete Milestone Modal ----------

type DeleteMilestoneTMDInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
}

type DeleteMilestoneTMDResponse struct {
	Message     string `json:"message"`
	MilestoneID string `json:"milestone_id"`
}

type DeleteMilestoneTMDOutput struct {
	Body DeleteMilestoneTMDResponse
}

// ---------- 7. View Tasks Modal ----------

type GetMilestoneTasksInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
}

type MilestoneTaskItem struct {
	SlNo           int     `json:"sl_no"`
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Description    string  `json:"description,omitempty"`
	Assignee       string  `json:"assignee"`
	AssigneeAvatar string  `json:"assignee_avatar,omitempty"`
	StartDate      *string `json:"start_date,omitempty"`
	EndDate        *string `json:"end_date,omitempty"`
	Status         string  `json:"status"`
}

type MilestoneTasksResponse struct {
	MilestoneID   string              `json:"milestone_id"`
	MilestoneName string              `json:"milestone_name"`
	Tasks         []MilestoneTaskItem `json:"tasks"`
}

type MilestoneTasksOutput struct {
	Body MilestoneTasksResponse
}

// ---------- 8. Approve Milestone Modal ----------

type ApproveMilestoneTMDRequestBody struct {
	Feedback string `json:"feedback,omitempty" maxLength:"2000" example:"Deliverables approved and tested"`
}

type ApproveMilestoneTMDInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
	Body        ApproveMilestoneTMDRequestBody
}

type ApproveMilestoneTMDResponse struct {
	Message              string `json:"message"`
	MilestoneID          string `json:"milestone_id"`
	Status               string `json:"status"`
	OverallQuestProgress int    `json:"overall_quest_progress"`
	CanApproveQuest      bool   `json:"can_approve_quest"`
}

type ApproveMilestoneTMDOutput struct {
	Body ApproveMilestoneTMDResponse
}

// ---------- 9. Cancel Milestone Approval Modal ----------

type CancelMilestoneApprovalTMDRequestBody struct {
	Reason string `json:"reason" required:"true" minLength:"5" maxLength:"2000" example:"Revisions required on mobile layouts"`
}

type CancelMilestoneApprovalTMDInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
	Body        CancelMilestoneApprovalTMDRequestBody
}

type CancelMilestoneApprovalTMDResponse struct {
	Message              string `json:"message"`
	MilestoneID          string `json:"milestone_id"`
	Status               string `json:"status"`
	OverallQuestProgress int    `json:"overall_quest_progress"`
	CanApproveQuest      bool   `json:"can_approve_quest"`
}

type CancelMilestoneApprovalTMDOutput struct {
	Body CancelMilestoneApprovalTMDResponse
}

// ---------- 10. Approve Quest Modal ----------

type ApproveQuestTMDRequestBody struct {
	Rating   int    `json:"rating" required:"true" minimum:"1" maximum:"5" example:"5"`
	Feedback string `json:"feedback" required:"true" minLength:"5" maxLength:"2000" example:"Outstanding work delivered on time"`
}

type ApproveQuestTMDInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
	Body    ApproveQuestTMDRequestBody
}

type ApproveQuestTMDResponse struct {
	Message     string    `json:"message"`
	QuestID     string    `json:"quest_id"`
	Status      string    `json:"status"`
	CompletedAt time.Time `json:"completed_at"`

	// Wallet movement caused by completion: pending hold → available.
	UnlockedToAvailableMinor    int64   `json:"unlocked_to_available_minor" example:"2500000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
	UnlockedToAvailable         float64 `json:"unlocked_to_available" example:"25000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	WalletAvailableBalanceMinor int64   `json:"wallet_available_balance_minor" example:"3900000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
	WalletPendingBalanceMinor   int64   `json:"wallet_pending_balance_minor" example:"1000000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
}

type ApproveQuestTMDOutput struct {
	Body ApproveQuestTMDResponse
}

// ---------- 11. Cancel Quest Approval Modal ----------

type CancelQuestApprovalTMDRequestBody struct {
	Reason string `json:"reason" required:"true" minLength:"5" maxLength:"2000" example:"Post-delivery integration defect requires patch"`
}

type CancelQuestApprovalTMDInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
	Body    CancelQuestApprovalTMDRequestBody
}

type CancelQuestApprovalTMDResponse struct {
	Message string `json:"message"`
	QuestID string `json:"quest_id"`
	Status  string `json:"status"`

	// Wallet movement caused by reopening: available → pending hold.
	RelockedToPendingMinor      int64   `json:"relocked_to_pending_minor" example:"2500000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
	RelockedToPending           float64 `json:"relocked_to_pending" example:"25000" doc:"Amount in rupees (major units). 10000 = ₹10,000.00 INR. NOT paise."`
	WalletAvailableBalanceMinor int64   `json:"wallet_available_balance_minor" example:"1400000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
	WalletPendingBalanceMinor   int64   `json:"wallet_pending_balance_minor" example:"3500000" doc:"Amount in paise (minor units). 7500000 = ₹75,000.00 INR"`
}

type CancelQuestApprovalTMDOutput struct {
	Body CancelQuestApprovalTMDResponse
}

// ---------- 12. Recent Activities Drawer ----------

type GetQuestActivitiesTMDInput struct {
	QuestID string `path:"quest_id" format:"uuid" doc:"Quest ID"`
	Days    int    `query:"days" doc:"Only activities from the last N days (0 = all)" default:"0" minimum:"0" maximum:"365"`
	Limit   int    `query:"limit" doc:"Maximum items" default:"20" minimum:"1" maximum:"100"`
	Offset  int    `query:"offset" doc:"Offset items" default:"0" minimum:"0"`
}

type QuestActivitiesTMDResponse struct {
	QuestID    string               `json:"quest_id"`
	Total      int64                `json:"total"`
	Activities []RecentActivityItem `json:"activities"`
}

type QuestActivitiesTMDOutput struct {
	Body QuestActivitiesTMDResponse
}

// ---------- 13. Task Operations (Create Task & Status Update) ----------

type CreateMilestoneTaskRequestBody struct {
	Title       string     `json:"title" required:"true" minLength:"2" maxLength:"255" example:"Navbar Wireframe"`
	Description string     `json:"description,omitempty" maxLength:"5000" example:"Design responsive navigation component"`
	StartDate   *time.Time `json:"start_date,omitempty"`
	EndDate     *time.Time `json:"end_date,omitempty"`
	AssigneeID  *string    `json:"assignee_id,omitempty" format:"uuid"`
	Status      string     `json:"status,omitempty" minLength:"1" maxLength:"50" example:"todo"`
}

type CreateMilestoneTaskInput struct {
	MilestoneID string `path:"milestone_id" format:"uuid" doc:"Milestone ID"`
	Body        CreateMilestoneTaskRequestBody
}

type CreateMilestoneTaskOutput struct {
	Status int `json:"-" huma:"status:201"`
	Body   MilestoneTaskItem
}

type UpdateTaskStatusRequestBody struct {
	Status string `json:"status" required:"true" minLength:"1" maxLength:"50" example:"in_progress"`
}

type UpdateTaskStatusInput struct {
	TaskID string `path:"task_id" format:"uuid" doc:"Task ID"`
	Body   UpdateTaskStatusRequestBody
}

type UpdateTaskStatusOutput struct {
	Body MilestoneTaskItem
}
