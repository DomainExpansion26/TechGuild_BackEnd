package routes

import (
	"techguild-backend/middleware"
	helpctl "techguild-backend/modules/helpandsupport/controller"
	helpdto "techguild-backend/modules/helpandsupport/dto"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

func RegisterHelpSupportRoutes(api huma.API, c *helpctl.HelpSupportController) {
	bearer := []map[string][]string{{"BearerAuth": {}}}
	clientMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
		middleware.ClientMiddlewareHuma(api),
	}
	adminMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
		middleware.AdminMiddlewareHuma(api),
	}

	huma.Register(api, huma.Operation{
		Security:     bearer,
		OperationID:  "create-help-ticket",
		Method:       "POST",
		Path:         "/v1/help/ticket",
		Tags:         []string{"Client / Help & Support"},
		Summary:      "[Client] Create a support ticket",
		Description:  "Submit a support ticket as multipart/form-data with `subject` and `description`. Optional attachments can be sent as repeated `files` fields (aliases: `file`, `attachments`): maximum 5 files, PNG/JPG/JPEG/PDF/DOCX, maximum 2MB each. The ticket starts in Pending status with a unique numeric serial number.",
		MaxBodyBytes: int64(5*utils.MaxUploadBytes + 2*1024*1024),
		Middlewares:  clientMw,
	}, c.CreateTicketHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "list-help-tickets",
		Method:      "GET",
		Path:        "/v1/help/tickets",
		Tags:        []string{"Client / Help & Support"},
		Summary:     "[Client] List my support tickets",
		Description: "Returns the authenticated client's tickets ordered from most recent to least recent. Paginated with a maximum of 6 tickets per page.",
		Middlewares: clientMw,
	}, c.ListTicketsHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "get-help-ticket",
		Method:      "GET",
		Path:        "/v1/help/ticket/{tid}",
		Tags:        []string{"Client / Help & Support"},
		Summary:     "[Client] Get my support ticket description",
		Description: "Returns only the description for a ticket belonging to the authenticated client. `tid` is the numeric ticket serial number.",
		Middlewares: clientMw,
	}, c.GetTicketHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "create-help-feedback",
		Method:      "POST",
		Path:        "/v1/help/feedback",
		Tags:        []string{"Client / Help & Support"},
		Summary:     "[Client] Submit help & support feedback",
		Description: "Submit a rating from 0 to 5 in increments of 0.5 with up to 200 characters of feedback.",
		Middlewares: clientMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: helpdto.CreateHelpFeedbackBody{
						Stars:    4.5,
						Feedback: "Great support experience, thank you!",
					},
				},
			},
		},
	}, c.CreateFeedbackHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "admin-list-help-feedback",
		Method:      "GET",
		Path:        "/v1/admin/help/feedback",
		Tags:        []string{"Admin / Help & Support"},
		Summary:     "[Admin] List support feedback",
		Description: "Returns feedback with the submitting user, stars, and feedback text, ordered most recent first. Paginated with a maximum of 10 items per page.",
		Middlewares: adminMw,
	}, c.AdminListFeedbackHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "admin-list-help-tickets",
		Method:      "GET",
		Path:        "/v1/admin/help/tickets",
		Tags:        []string{"Admin / Help & Support"},
		Summary:     "[Admin] List all support tickets",
		Description: "Returns all client support tickets ordered most recent first, paginated with a maximum of 6 tickets per page.",
		Middlewares: adminMw,
	}, c.AdminListTicketsHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "admin-get-help-ticket",
		Method:      "GET",
		Path:        "/v1/admin/help/ticket/{tid}",
		Tags:        []string{"Admin / Help & Support"},
		Summary:     "[Admin] Get a support ticket with attachments",
		Description: "Returns the ticket description and all attached files. `tid` is the numeric ticket serial number.",
		Middlewares: adminMw,
	}, c.AdminGetTicketHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "admin-update-help-ticket-status",
		Method:      "POST",
		Path:        "/v1/admin/help/ticket/{tid}/status",
		Tags:        []string{"Admin / Help & Support"},
		Summary:     "[Admin] Update support ticket status",
		Description: "Update a ticket's status. Allowed status values: Resolved, Pending, Closed.",
		Middlewares: adminMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: helpdto.UpdateHelpTicketStatusBody{Status: "Resolved"},
				},
			},
		},
	}, c.AdminUpdateTicketStatusHandler)
}
