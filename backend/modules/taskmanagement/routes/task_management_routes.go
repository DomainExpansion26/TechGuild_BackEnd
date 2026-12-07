package routes

import (
	taskmanagementctl "techguild-backend/modules/taskmanagement/controller"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/middleware"
)

// RegisterTaskManagementRoutes registers all Client Task Management (TMD) routes.
func RegisterTaskManagementRoutes(api huma.API) {
	taskmanagementctl.InitTaskManagementController()

	clientAuthMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
		middleware.ClientMiddlewareHuma(api),
	}
	generalAuthMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
	}

	// 1. Get Metrics (Active Quests, Pending Reviews, Tasks in Progress, Upcoming Deadlines, Completed)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-tmd-metrics",
		Method:      "GET",
		Path:        "/v1/client/task-management/metrics",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Get task management dashboard metrics",
		Description: "Returns the 5 KPI cards (active quests, milestones, tasks, pending reviews, upcoming deadlines) scoped to the caller's quests. active_quests counts strictly in_progress; pending_reviews counts awaiting_client_review + submitted_for_release; upcoming_deadlines counts unreleased milestones due within 7 days or overdue. Optionally scoped to one quest via quest_id.",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.GetTaskManagementMetricsHandler)

	// 2. Get Active Quests (Multi-Quest Banner & Dropdown Switcher)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-tmd-active-quests",
		Method:      "GET",
		Path:        "/v1/client/task-management/quests/active",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] List client's quests (Multi-Quest Table)",
		Description: "Multi-Quest Table rows with status/sort filters (status=active|completed|closed|all, sort=default|due_soon|priority). Each row carries priority, starts_on/ends_on, days_left, progress_percent, milestone counts, and assignee_name/type/verified.",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.GetActiveQuestsHandler)

	// 3. Get Quest Dashboard Details & Donut Chart
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-tmd-quest-dashboard",
		Method:      "GET",
		Path:        "/v1/client/task-management/quests/{quest_id}/dashboard",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Get quest dashboard overview",
		Description: "Returns quest details, assigned freelancer information, donut chart milestone distribution, and recent activity preview.",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.GetQuestDashboardHandler)

	// 4. Get Milestones Table
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-tmd-quest-milestones",
		Method:      "GET",
		Path:        "/v1/client/task-management/quests/{quest_id}/milestones",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Get milestones table for quest",
		Description: "Returns the table rows with task counts, individual progress, dates, amounts, and statuses.",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.GetQuestMilestonesTableHandler)

	// 5. Add Milestone (Modal)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "add-tmd-milestone",
		Method:      "POST",
		Path:        "/v1/client/task-management/quests/{quest_id}/milestones",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] DEPRECATED — use POST /v1/quests/{id}/milestones",
		Deprecated:  true,
		Description: "DEPRECATED. Returns 410 Gone. Milestones are created by the assigned freelancer via POST /v1/quests/{id}/milestones and must go through the review/agreement/funding flow.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.AddMilestoneRequestBody{
						Title:       "Responsive Design & Mobile Optimization",
						Description: "Complete responsive layouts for tablet and mobile.",
						Amount:      10000,
						DueDays:     7,
					},
				},
			},
		},
	}, taskmanagementctl.AddMilestoneHandler)

	// 6. Delete Milestone (Modal)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-tmd-milestone",
		Method:      "DELETE",
		Path:        "/v1/client/task-management/milestones/{milestone_id}",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Delete a milestone and its tasks",
		Description: "Removes a milestone from an active quest. Only milestones in draft or revision_requested state can be deleted.",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.DeleteMilestoneTMDHandler)

	// 7. View Tasks (Modal)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-tmd-milestone-tasks",
		Method:      "GET",
		Path:        "/v1/client/task-management/milestones/{milestone_id}/tasks",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] View tasks under a milestone",
		Description: "Returns the list of granular tasks for the View Tasks modal.",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.GetMilestoneTasksHandler)

	// 8. Approve Milestone (Modal)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "approve-tmd-milestone",
		Method:      "POST",
		Path:        "/v1/client/task-management/milestones/{milestone_id}/approve",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] DEPRECATED — use POST /v1/quests/{id}/milestones/{milestone_id}/release",
		Deprecated:  true,
		Description: "DEPRECATED. Returns 410 Gone. A milestone is marked released only by the escrow release flow (POST /v1/quests/{id}/milestones/{milestone_id}/release), which moves money into the freelancer wallet.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Required: false,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.ApproveMilestoneTMDRequestBody{
						Feedback: "Deliverables approved and tested",
					},
				},
			},
		},
	}, taskmanagementctl.ApproveMilestoneTMDHandler)

	// 9. Cancel Milestone Approval (Modal)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "cancel-tmd-milestone-approval",
		Method:      "POST",
		Path:        "/v1/client/task-management/milestones/{milestone_id}/cancel-approval",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] DEPRECATED — no longer supported",
		Deprecated:  true,
		Description: "DEPRECATED. Returns 410 Gone. Releasing a milestone moves money to the freelancer wallet and cannot be reverted through this endpoint.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.CancelMilestoneApprovalTMDRequestBody{
						Reason: "Revisions required on mobile layouts",
					},
				},
			},
		},
	}, taskmanagementctl.CancelMilestoneApprovalTMDHandler)

	// 10. Approve Quest (Modal)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "approve-tmd-quest",
		Method:      "POST",
		Path:        "/v1/client/task-management/quests/{quest_id}/approve",
		Tags:        []string{"Client / Milestones & Escrow"},
		Summary:     "[Client] Final sign-off and quest completion",
		Description: "Marks the entire quest as completed. Requires every milestone to be released AND fully settled (MilestonePayment released + EscrowTransaction released), and collects rating and review.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.ApproveQuestTMDRequestBody{
						Rating:   5,
						Feedback: "Outstanding work delivered on time",
					},
				},
			},
		},
	}, taskmanagementctl.ApproveQuestTMDHandler)

	// 11. Cancel Quest Approval (Dispute/Reopen)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "cancel-tmd-quest-approval",
		Method:      "POST",
		Path:        "/v1/client/task-management/quests/{quest_id}/cancel-approval",
		Tags:        []string{"Client / Milestones & Escrow"},
		Summary:     "[Client] Cancel quest approval and reopen",
		Description: "Reverts a completed quest back to in_progress with a required justification reason.",
		Middlewares: clientAuthMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.CancelQuestApprovalTMDRequestBody{
						Reason: "Post-delivery integration defect requires patch",
					},
				},
			},
		},
	}, taskmanagementctl.CancelQuestApprovalTMDHandler)

	// 12. Recent Activities Drawer
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-tmd-quest-activities",
		Method:      "GET",
		Path:        "/v1/client/task-management/quests/{quest_id}/activities",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Get chronological activity audit log for a quest",
		Description: "Powers the Recent Activities drawer. Optional days=N filters to the trailing window (e.g. days=7 for the 'Last 7 days' pill).",
		Middlewares: clientAuthMw,
	}, taskmanagementctl.GetQuestActivitiesTMDHandler)

	// 13. Create Task Under Milestone (Operational)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "create-tmd-milestone-task",
		Method:      "POST",
		Path:        "/v1/client/task-management/milestones/{milestone_id}/tasks",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Create a task under a milestone",
		Description: "Creates an actionable task under a milestone. Caller must be the quest client or the assigned freelancer, and the milestone must be in draft, revision_in_progress, or work_in_progress.",
		Middlewares: generalAuthMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.CreateMilestoneTaskRequestBody{
						Title:       "UPI Intent Flow",
						Description: "Implement UPI intent deep-link and failure-retry states.",
						AssigneeID:  utils.Ptr("d3b07384-d9a1-4e2b-8f3c-6a5b4c3d2e1f"),
						Status:      "todo",
					},
				},
			},
		},
	}, taskmanagementctl.CreateMilestoneTaskHandler)

	// 14. Update Task Status (Operational)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-tmd-task-status",
		Method:      "PATCH",
		Path:        "/v1/client/task-management/tasks/{task_id}/status",
		Tags:        []string{"Client / Task Management"},
		Summary:     "[Client] Update status of a task",
		Description: "Updates task status to todo, in_progress, or completed. Caller must be the quest client or the assigned freelancer, and the parent milestone must be in draft, revision_in_progress, or work_in_progress.",
		Middlewares: generalAuthMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: taskmanagementdto.UpdateTaskStatusRequestBody{
						Status: "in_progress",
					},
				},
			},
		},
	}, taskmanagementctl.UpdateTaskStatusHandler)
}
