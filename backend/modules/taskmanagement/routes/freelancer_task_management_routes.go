package routes

import (
	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/middleware"
	taskmanagementctl "techguild-backend/modules/taskmanagement/controller"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	"techguild-backend/utils"
)

// RegisterFreelancerTaskManagementRoutes registers the Solo Freelancer Task
// Management Dashboard (/v1/freelancer/task-management/*) for individual
// freelancers on solo quests (party_id IS NULL). Solo isolation is enforced in
// the service/repository layer, never by middleware.
func RegisterFreelancerTaskManagementRoutes(api huma.API) {
	taskmanagementctl.InitFreelancerTMDController()

	authMw := huma.Middlewares{middleware.AuthMiddlewareHuma(api)}
	bearer := []map[string][]string{{"BearerAuth": {}}}
	tag := "Freelancer / Task Management"

	// 1. Dashboard summary
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "get-freelancer-tmd-summary",
		Method:      "GET",
		Path:        "/v1/freelancer/task-management/summary",
		Tags:        []string{tag},
		Summary:     "[Freelancer] Get solo task management summary",
		Description: "Aggregate KPIs for the freelancer's solo quests: active quests, milestone and task counts, pending reviews, and this month's earnings. Optionally scope to one quest via quest_id.",
		Middlewares: authMw,
	}, taskmanagementctl.GetFreelancerSummaryHandler)

	// 2. Active quests (banner + switcher)
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "get-freelancer-tmd-active-quests",
		Method:      "GET",
		Path:        "/v1/freelancer/task-management/quests/active",
		Tags:        []string{tag},
		Summary:     "[Freelancer] List caller's solo quests (Multi-Quest Table)",
		Description: "Multi-Quest Table rows for solo quests where the caller is the assigned freelancer. Filter with status (active|completed|closed|all) and order with sort (default|due_soon|priority); each row carries has_milestones so the UI toggles between '+ Create Milestones' and 'View Milestones' without extra calls.",
		Middlewares: authMw,
	}, taskmanagementctl.ListFreelancerActiveQuestsHandler)

	// 3. Per-quest dashboard
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "get-freelancer-tmd-quest-dashboard",
		Method:      "GET",
		Path:        "/v1/freelancer/task-management/quests/{quest_id}/dashboard",
		Tags:        []string{tag},
		Summary:     "[Freelancer] Get solo quest dashboard",
		Description: "Quest card, milestone donut breakdown, and a recent-activity preview for one solo quest.",
		Middlewares: authMw,
	}, taskmanagementctl.GetFreelancerQuestDashboardHandler)

	// 4. Cross-quest activity feed
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "get-freelancer-tmd-activities",
		Method:      "GET",
		Path:        "/v1/freelancer/task-management/activities",
		Tags:        []string{tag},
		Summary:     "[Freelancer] Get cross-quest activity feed",
		Description: "Chronological activity across the caller's solo quests within a trailing day window.",
		Middlewares: authMw,
	}, taskmanagementctl.ListFreelancerActivitiesHandler)

	// 5. Verify deliverable (multipart)
	huma.Register(api, huma.Operation{
		Security:     bearer,
		OperationID:  "verify-freelancer-tmd-deliverable",
		Method:       "POST",
		Path:         "/v1/freelancer/task-management/milestones/{milestone_id}/verify",
		Tags:         []string{tag},
		Summary:      "[Freelancer] Verify a milestone deliverable",
		Description:  "Uploads a deliverable (multipart form field `file`; xlsx, docx, pdf, zip, or image up to 10 MiB), scores it against the milestone's tasks, and returns completion percentages with a temporary upload URL.",
		Middlewares:  authMw,
		MaxBodyBytes: utils.MaxVerifyUploadBytes,
	}, taskmanagementctl.VerifyFreelancerDeliverableHandler)

	// 6. Export package
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "create-freelancer-tmd-export-package",
		Method:      "POST",
		Path:        "/v1/freelancer/task-management/milestones/{milestone_id}/export-package",
		Tags:        []string{tag},
		Summary:     "[Freelancer] Create an export package",
		Description: "Stores a verified deliverable as a MilestoneExportPackage (status ready_to_upload, expires in 14 days) for the Deliverable Export Library.",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.FreelancerTMDExportPackageBody{
						FileName:            "milestone-1-deliverable.zip",
						TempUploadURL:       "https://res.cloudinary.com/techguild/raw/upload/milestone-1-deliverable.zip",
						VerificationPercent: 80,
						CompletedItems:      []string{"Navbar Wireframe"},
						PendingItems:        []string{"Footer Component"},
					},
				},
			},
		},
	}, taskmanagementctl.ExportFreelancerPackageHandler)

	// 7. Export library listing
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "list-freelancer-tmd-exported-packages",
		Method:      "GET",
		Path:        "/v1/freelancer/task-management/exported-packages",
		Tags:        []string{tag},
		Summary:     "[Freelancer] List exported packages",
		Description: "Lists the caller's export packages, auto-expiring any whose 14-day window has lapsed, newest first.",
		Middlewares: authMw,
	}, taskmanagementctl.ListFreelancerExportedPackagesHandler)

	// 8. Submit work
	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "submit-freelancer-tmd-work",
		Method:      "POST",
		Path:        "/v1/freelancer/task-management/milestones/{milestone_id}/submit-work",
		Tags:        []string{tag},
		Summary:     "[Freelancer] Submit milestone work for review",
		Description: "Attaches an export package, an external link, and/or media URLs to the milestone, marks the package used, and moves a funded, work_in_progress milestone to submitted_for_release (the state POST /v1/quests/{id}/milestones/{milestone_id}/release expects).",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.FreelancerTMDSubmitWorkBody{
						PackageID:    utils.Ptr("3e5b1a2c-4d6f-4a7b-8c9d-0e1f2a3b4c5d"),
						ExternalLink: utils.Ptr("https://www.figma.com/file/example/deliverable"),
						MediaURLs:    []string{"https://res.cloudinary.com/techguild/image/upload/preview-1.png"},
					},
				},
			},
		},
	}, taskmanagementctl.SubmitFreelancerWorkHandler)
}
