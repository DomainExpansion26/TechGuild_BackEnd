package routes

import (
	"techguild-backend/middleware"
	paymentsctl "techguild-backend/modules/payments/controller"
	paymentsdto "techguild-backend/modules/payments/dto"

	"github.com/danielgtaylor/huma/v2"
)

func RegisterMilestoneReleaseRoutes(
	api huma.API,
	c *paymentsctl.MilestoneReleaseController,
) {
	authMw := huma.Middlewares{middleware.AuthMiddlewareHuma(api)}
	bearer := []map[string][]string{{"BearerAuth": {}}}

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "submit-milestone-for-release",
		Method:      "POST",
		Path:        "/v1/quests/{id}/milestones/{milestone_id}/submit-for-release",
		Tags:        []string{"Freelancer / Milestones & Deliverables"},
		Summary:     "[Freelancer] Submit completed milestone for release",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: false,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: paymentsdto.SubmitForReleaseBody{
						Note: "All tasks completed and tested",
					},
				},
			},
		},
	}, c.SubmitForReleaseHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "release-quest-milestone",
		Method:      "POST",
		Path:        "/v1/quests/{id}/milestones/{milestone_id}/release",
		Tags:        []string{"Client / Milestones & Escrow"},
		Summary:     "[Client] Release escrow to freelancer wallet",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: paymentsdto.ReleaseMilestoneBody{
						IdempotencyKey: "release-ms-42-xyz",
						Note:           "Great work, releasing payment",
					},
				},
			},
		},
	}, c.ReleaseMilestoneHandler)
}
