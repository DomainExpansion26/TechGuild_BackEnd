package routes

import (
	questboardctl "techguild-backend/modules/questboard/controller"
	questboarddto "techguild-backend/modules/questboard/dto"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/middleware"
)

// RegisterQuestRoutes registers all quest-related routes with Huma.
func RegisterQuestRoutes(api huma.API, c *questboardctl.QuestController) {
	clientAuthMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
		middleware.ClientMiddlewareHuma(api),
	}

	generalAuthMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
	}

	// 1. Task P2-3.2: Create Quest Draft (Client Only)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "create-quest",
		Method:      "POST",
		Path:        "/v1/quests",
		Tags:        []string{"Client / Quest Board"},
		Summary:     "[Client] Create a quest draft",
		Description: "Allows authenticated and verified clients to create a quest draft with milestones and skill requirements. The minimum required rank is auto-computed based on the budget progression matrix (minimum budget ₹1,000).",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: questboarddto.CreateQuestBody{
						Title:           "Website Redesign for FinTech Startup",
						Description:     "Project focuses on modernizing the user interface and streamlining the user experience for our flagship digital banking dashboard.",
						Category:        "UI/UX Design",
						Industry:        "FinTech",
						Complexity:      "intermediate",
						BudgetMinor:     7500000, // ₹75,000.00
						TimelineDays:    20,
						QuestType:       "standard",
						ExperienceLevel: "senior",
						SoftSkills:      []string{"Leadership", "Communication"},
						Languages: []questboarddto.CreateQuestLanguageInput{
							{Name: "English", Proficiency: "Native/Bilingual"},
						},
						Skills: []questboarddto.CreateQuestSkillInput{
							{Name: "Figma", ProficiencyLevel: "expert", IsCore: true},
							{Name: "React", ProficiencyLevel: "intermediate", IsCore: true},
							{Name: "Tailwind CSS", ProficiencyLevel: "intermediate", IsCore: false},
						},
					},
				},
			},
		},
	}, questboardctl.CreateQuestHandler)

	// 2.Publish Quest (Client Only)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "publish-quest",
		Method:      "POST",
		Path:        "/v1/quests/{id}/publish",
		Tags:        []string{"Client / Quest Board"},
		Summary:     "[Client] Publish quest (open for acceptance)",
		Description: "Validates quest is in draft status, sets quest status to open and records the publish timestamp. No payment or escrow movement happens here: escrow is funded per-milestone via POST /v1/quests/{id}/milestones/{milestone_id}/fund once a milestone is agreed. The request body is optional and ignored: funding_method and fund_escrow_now are deprecated and ignored.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: questboarddto.PublishQuestBody{},
				},
			},
		},
	}, questboardctl.PublishQuestHandler)

	// 3.List Quests (Tier-Locked Asymmetric Visibility)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "list-quests",
		Method:      "GET",
		Path:        "/v1/quests",
		Tags:        []string{"Common / Quest Discovery"},
		Summary:     "[Common] List quests (tier-locked visibility)",
		Description: "Returns public marketplace quests with asymmetric tier visibility (requester rank >= quest required_min_rank). Supports cursor-based pagination and filtering.",
		Middlewares: generalAuthMw,
	}, questboardctl.ListQuestsHandler)

	// 4a. Saved quests — static path must be registered before /v1/quests/{id}.
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "list-saved-quests",
		Method:      "GET",
		Path:        "/v1/quests/saved",
		Tags:        []string{"Common / Quest Discovery"},
		Summary:     "[Common] List bookmarked quests",
		Description: "Returns every quest the authenticated caller bookmarked, newest first.",
		Middlewares: generalAuthMw,
	}, c.ListSavedQuestsHandler)

	// 4b. Freelancer quest board summary — static path, registered before /v1/quests/{id}.
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-quest-board-summary",
		Method:      "GET",
		Path:        "/v1/quests/board/summary",
		Tags:        []string{"Freelancer / Quest Board"},
		Summary:     "[Freelancer] Freelancer quest board summary",
		Description: "Returns the caller's application KPIs, latest applications and rank-eligible quests ranked by skill match.",
		Middlewares: generalAuthMw,
	}, c.BoardSummaryHandler)

	// 4c. Client quest board summary — static path, registered before /v1/quests/{id}.
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-client-quest-summary",
		Method:      "GET",
		Path:        "/v1/quests/client/summary",
		Tags:        []string{"Client / Quest Board"},
		Summary:     "[Client] Client quest board summary",
		Description: "Returns the caller's quest and application KPIs plus recently updated quests.",
		Middlewares: clientAuthMw,
	}, c.ClientSummaryHandler)

	// 4d. Cross-quest activity feed — static path, registered before /v1/quests/{id}.
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "list-quest-activity",
		Method:      "GET",
		Path:        "/v1/quests/activity",
		Tags:        []string{"Common / Quest Discovery"},
		Summary:     "[Common] List cross-quest activity",
		Description: "Paginated chronological activity across quests the caller owns, is assigned to, or has applied to.",
		Middlewares: generalAuthMw,
	}, c.ListQuestActivityHandler)

	// 4.Get Quest Details
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-quest-details",
		Method:      "GET",
		Path:        "/v1/quests/{id}",
		Tags:        []string{"Common / Quest Discovery"},
		Summary:     "[Common] Get quest details",
		Description: "Returns full quest details including milestones and required skills, if visible to the requester according to tier hierarchy and ownership. For an applicant, quest_process returns Quest saved, Application submitted, Application viewed by client, and Shortlisted stages with timestamps and activity-log availability.",
		Middlewares: generalAuthMw,
	}, questboardctl.GetQuestDetailsHandler)

	// 4e. Quest activity timeline
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-quest-activity",
		Method:      "GET",
		Path:        "/v1/quests/{id}/activity",
		Tags:        []string{"Common / Quest Discovery"},
		Summary:     "[Common] Get quest activity timeline",
		Description: "Chronological activity events for one quest, visible to the owner, assigned talent, active party members, applicants, and admins.",
		Middlewares: generalAuthMw,
	}, c.GetQuestActivityHandler)

	// 5.Reject / Cancel Quest (Client Only)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "reject-quest",
		Method:      "POST",
		Path:        "/v1/quests/{id}/reject",
		Tags:        []string{"Client / Quest Board"},
		Summary:     "[Client] Reject / cancel quest",
		Description: "Validates quest is not already cancelled/completed, refunds every milestone still in a refundable state (work_in_progress, submitted_for_release) through the escrow refund flow, then marks the quest cancelled. Returns 409 for legacy quest-level escrow, which needs manual reconciliation.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: questboarddto.RejectQuestBody{
						Reason: "Project requirements changed",
					},
				},
			},
		},
	}, c.RejectQuestHandler)

	// 6. Update Draft Quest (Client Only)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-quest",
		Method:      "PATCH",
		Path:        "/v1/quests/{id}",
		Tags:        []string{"Client / Quest Board"},
		Summary:     "[Client] Update a draft quest",
		Description: "Partially updates a quest the caller owns. Only drafts are editable (409 otherwise). Changing the budget re-derives the required minimum rank. Providing skills replaces the whole skill set.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: questboarddto.UpdateQuestBody{
						Title:        strPtr("Website Redesign for FinTech Startup v2"),
						BudgetMinor:  int64Ptr(9000000), // ₹90,000.00
						TimelineDays: utils.Ptr(50),
						Skills: utils.Ptr([]questboarddto.CreateQuestSkillInput{
							{Name: "Figma", ProficiencyLevel: "expert", IsCore: true},
							{Name: "React", ProficiencyLevel: "advanced", IsCore: true},
						}),
					},
				},
			},
		},
	}, c.UpdateQuestHandler)

	// 7. Toggle Quest Bookmark
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "save-quest",
		Method:      "POST",
		Path:        "/v1/quests/{id}/save",
		Tags:        []string{"Common / Quest Discovery"},
		Summary:     "[Common] Bookmark / unbookmark a quest",
		Description: "Toggles the caller's bookmark for this quest and returns the resulting state. This operation takes no request body; it is identified by the quest path parameter only.",
		Middlewares: generalAuthMw,
	}, c.SaveQuestHandler)

	// 8. Delete Draft Quest (Client Only)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-quest",
		Method:      "DELETE",
		Path:        "/v1/quests/{id}",
		Tags:        []string{"Client / Quest Board"},
		Summary:     "[Client] Delete a draft quest",
		Description: "Deletes a quest the caller owns. Only drafts can be deleted (409 otherwise).",
		Middlewares: clientAuthMw,
	}, c.DeleteQuestHandler)
}

func strPtr(s string) *string { return &s }

func int64Ptr(v int64) *int64 { return &v }
