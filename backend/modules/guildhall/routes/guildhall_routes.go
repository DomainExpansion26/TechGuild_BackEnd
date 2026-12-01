package routes

import (
	guildhallctl "techguild-backend/modules/guildhall/controller"
	guildhalldto "techguild-backend/modules/guildhall/dto"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/middleware"
)

func stringPointer(value string) *string {
	return &value
}

func RegisterGuildhallRoutes(api huma.API) {
	authMiddleware := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api),
	}

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "list-guildhall-posts",
		Method:      "GET",
		Path:        "/v1/guildhall/posts",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] List Guildhall posts",
		Middlewares: authMiddleware,
	}, guildhallctl.ListGuildhallPostsHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-guildhall-post",
		Method:      "GET",
		Path:        "/v1/guildhall/posts/{post_id}",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Get a Guildhall post by ID",
		Middlewares: authMiddleware,
	}, guildhallctl.GetGuildhallPostHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-guildhall-post",
		Method:      "PATCH",
		Path:        "/v1/guildhall/posts/{post_id}",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Update a Guildhall post",
		Middlewares: authMiddleware,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: guildhalldto.UpdateGuildhallPostBody{
						Title:   stringPointer("Updated: How do you approach API versioning?"),
						Content: stringPointer("Editing to add our contract-first workflow and the deprecation policy we now use."),
						LinkURL: stringPointer("https://techguild.in/blog/api-versioning"),
					},
				},
			},
		},
	}, guildhallctl.UpdateGuildhallPostHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-guildhall-post",
		Method:      "DELETE",
		Path:        "/v1/guildhall/posts/{post_id}",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Delete a Guildhall post",
		Middlewares: authMiddleware,
	}, guildhallctl.DeleteGuildhallPostHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "like-guildhall-post",
		Method:      "PUT",
		Path:        "/v1/guildhall/posts/{post_id}/like",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Like a Guildhall post",
		Description: "Toggles the like on the post and takes no request body.",
		Middlewares: authMiddleware,
	}, guildhallctl.LikeGuildhallPostHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "unlike-guildhall-post",
		Method:      "DELETE",
		Path:        "/v1/guildhall/posts/{post_id}/like",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Remove your like from a Guildhall post",
		Middlewares: authMiddleware,
	}, guildhallctl.UnlikeGuildhallPostHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "cast-guildhall-poll-vote",
		Method:      "POST",
		Path:        "/v1/guildhall/posts/{post_id}/votes",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Vote in a Guildhall poll or change your vote",
		Middlewares: authMiddleware,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: guildhalldto.CastGuildhallVoteBody{Option: "PostgreSQL"},
				},
			},
		},
	}, guildhallctl.CastGuildhallVoteHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-guildhall-poll-results",
		Method:      "GET",
		Path:        "/v1/guildhall/posts/{post_id}/results",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Get results for a Guildhall poll after voting",
		Middlewares: authMiddleware,
	}, guildhallctl.GetGuildhallPollResultsHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "create-guildhall-post",
		Method:      "POST",
		Path:        "/v1/guildhall/posts",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Create a Guildhall post",
		Description: "The details object is type-specific. For opportunity posts it carries: engagement_type, location, budget_inr (rupees, major units — e.g. 250000 = ₹2,50,000), budget_period.",
		Middlewares: authMiddleware,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: guildhalldto.CreateGuildhallPostBody{
						Type:    "question",
						Title:   "How do you approach API versioning?",
						Content: "I'm comparing a few approaches and would appreciate your experience.",
					},
				},
			},
		},
	}, guildhallctl.CreateGuildhallPostHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "create-guildhall-comment",
		Method:      "POST",
		Path:        "/v1/guildhall/posts/{post_id}/comments",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Add a comment to a Guildhall post",
		Middlewares: authMiddleware,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: guildhalldto.CreateGuildhallCommentBody{Content: "Thanks for sharing this!"},
				},
			},
		},
	}, guildhallctl.CreateGuildhallCommentHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "list-guildhall-comments",
		Method:      "GET",
		Path:        "/v1/guildhall/posts/{post_id}/comments",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] List comments on a Guildhall post",
		Middlewares: authMiddleware,
	}, guildhallctl.ListGuildhallCommentsHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-guildhall-comment",
		Method:      "PATCH",
		Path:        "/v1/guildhall/comments/{comment_id}",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Update a Guildhall comment",
		Middlewares: authMiddleware,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: guildhalldto.UpdateGuildhallCommentBody{Content: "Updated comment text."},
				},
			},
		},
	}, guildhallctl.UpdateGuildhallCommentHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-guildhall-comment",
		Method:      "DELETE",
		Path:        "/v1/guildhall/comments/{comment_id}",
		Tags:        []string{"Common / Guildhall"},
		Summary:     "[Common] Soft-delete a Guildhall comment",
		Middlewares: authMiddleware,
	}, guildhallctl.DeleteGuildhallCommentHandler)
}
