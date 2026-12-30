package routes

import (
	"time"

	"techguild-chat/controllers"
	"techguild-chat/dto"
	"techguild-chat/middleware"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"
)

// RateLimitConfig configures per-user Redis rate limits (requests per minute).
type RateLimitConfig struct {
	MessagesPerMin int
	FilesPerMin    int
	SearchPerMin   int
}

// RegisterCommunicationRoutes registers all 20 ChatSystem endpoints with the Huma API
func RegisterCommunicationRoutes(
	api huma.API,
	redisClient *redis.Client,
	centrifugoProxySecret string,
	channelCtrl *controllers.ChannelController,
	temporaryChannelCtrl *controllers.TemporaryChannelController,
	messageCtrl *controllers.MessageController,
	fileCtrl *controllers.FileController,
	reactionCtrl *controllers.ReactionController,
	pinCtrl *controllers.PinController,
	searchCtrl *controllers.SearchController,
	centrifugoCtrl *controllers.CentrifugoController,
	rateLimits ...RateLimitConfig,
) {
	rl := RateLimitConfig{
		MessagesPerMin: 60,
		FilesPerMin:    10,
		SearchPerMin:   30,
	}
	if len(rateLimits) > 0 {
		if rateLimits[0].MessagesPerMin > 0 {
			rl.MessagesPerMin = rateLimits[0].MessagesPerMin
		}
		if rateLimits[0].FilesPerMin > 0 {
			rl.FilesPerMin = rateLimits[0].FilesPerMin
		}
		if rateLimits[0].SearchPerMin > 0 {
			rl.SearchPerMin = rateLimits[0].SearchPerMin
		}
	}

	authMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api, redisClient),
	}
	messagesMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api, redisClient),
		middleware.RateLimitHuma(api, redisClient, "messages", rl.MessagesPerMin, time.Minute),
	}
	filesMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api, redisClient),
		middleware.RateLimitHuma(api, redisClient, "files", rl.FilesPerMin, time.Minute),
	}
	searchMw := huma.Middlewares{
		middleware.AuthMiddlewareHuma(api, redisClient),
		middleware.RateLimitHuma(api, redisClient, "search", rl.SearchPerMin, time.Minute),
	}

	tags := []string{"Communication"}
	sec := []map[string][]string{{"BearerAuth": {}}}

	// 1. GET /v1/communication/channels — List user's channels (quest/party/dm, grouped by type)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "list-user-channels",
		Method:      "GET",
		Path:        "/v1/communication/channels",
		Tags:        tags,
		Summary:     "List user's channels",
		Description: "Returns all channels the authenticated user belongs to, grouped by type (`quest`, `party`, `dm`), with member count, mute state, last message preview, and last activity timestamp.",
		Middlewares: authMw,
	}, channelCtrl.ListChannelsHandler)

	// 2. POST /v1/communication/channels — Create 1:1 DM channel
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "create-dm-channel",
		Method:      "POST",
		Path:        "/v1/communication/channels",
		Tags:        tags,
		Summary:     "Create or get 1:1 DM channel",
		Description: "Creates a new 1:1 direct message channel (`dm-<uuid>`) between the authenticated user and `recipient_id`, or returns the existing DM channel if one already exists. Self-DMs return `400`.",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "UUID of the other user to start a 1:1 direct message with.",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.CreateDMChannelRequest{
						RecipientID: "123e4567-e89b-12d3-a456-426614174000",
					},
				},
			},
		},
	}, channelCtrl.CreateDMChannelHandler)

	// 3. GET /v1/communication/channels/{id} — Channel info (budget, duration, milestone count, member count)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "get-channel-info",
		Method:      "GET",
		Path:        "/v1/communication/channels/{id}",
		Tags:        tags,
		Summary:     "Get channel details",
		Description: "Returns channel metadata, total member count, and mute status for the caller. Quest channels additionally include `budget_minor` (paise), `budget_formatted`, `duration_days`, and `milestone_count`. Returns `404` if missing, `403` if not a member.",
		Middlewares: authMw,
	}, channelCtrl.GetChannelInfoHandler)

	// 4. GET /v1/communication/channels/{id}/members — List channel members with roles
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "list-channel-members",
		Method:      "GET",
		Path:        "/v1/communication/channels/{id}/members",
		Tags:        tags,
		Summary:     "List channel members",
		Description: "Returns all members of the channel with basic profile details, mute state, join timestamp, and role (`leader`, `admin`, `member`, `client`). Returns `404` if missing, `403` if not a member.",
		Middlewares: authMw,
	}, channelCtrl.ListChannelMembersHandler)

	// 5. PATCH /v1/communication/channels/{id}/mute — Mute/unmute channel notifications
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "mute-channel",
		Method:      "PATCH",
		Path:        "/v1/communication/channels/{id}/mute",
		Tags:        tags,
		Summary:     "Mute or unmute channel",
		Description: "Updates notification mute preference (`true` = muted, `false` = unmuted) for the authenticated user in this channel only.",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Boolean flag controlling channel notification muting for the current user.",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.MuteChannelRequest{Muted: true},
				},
			},
		},
	}, channelCtrl.MuteChannelHandler)

	// 5a. POST /v1/communication/temporary-chats — Start/get client-owned pre-hire temporary chat
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "start-temporary-chat",
		Method:      "POST",
		Path:        "/v1/communication/temporary-chats",
		Tags:        tags,
		Summary:     "Start or get temporary pre-hire chat",
		Description: "Client-only, idempotent. Creates a temporary 1:1 chat for a pending or shortlisted application on an open/published quest. Members are the client and applicant (party application: applying party leader only).",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Quest application to discuss before hiring.",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.StartTemporaryChatRequest{ApplicationID: "123e4567-e89b-12d3-a456-426614174000"},
				},
			},
		},
	}, temporaryChannelCtrl.StartTemporaryChatHandler)

	// 5b. POST /v1/communication/channels/{id}/end — End temporary chat (client only, read-only afterwards)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "end-temporary-chat",
		Method:      "POST",
		Path:        "/v1/communication/channels/{id}/end",
		Tags:        tags,
		Summary:     "End temporary pre-hire chat",
		Description: "Client-only, idempotent. Marks a temporary chat read-only and broadcasts `channel.ended`. Freelancers and other users receive `403`.",
		Middlewares: authMw,
	}, temporaryChannelCtrl.EndTemporaryChatHandler)

	// 6. GET /v1/communication/channels/{id}/messages — Get message history (paginated, cursor-based)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "get-channel-messages",
		Method:      "GET",
		Path:        "/v1/communication/channels/{id}/messages",
		Tags:        tags,
		Summary:     "List channel messages (cursor pagination)",
		Description: "Retrieves paginated message history with grouped emoji reaction summaries. Soft-deleted messages are returned as tombstones (`This message was deleted`). Query params: `limit` (default `20`, max `100`), `direction` (`before` default = newest-first, `after` = ascending after cursor), `cursor` (opaque token from `next_cursor`). Invalid cursor or direction returns `400`.",
		Middlewares: authMw,
	}, messageCtrl.GetMessagesHandler)

	// 7. POST /v1/communication/channels/{id}/messages — Send message (REST fallback, supports reply_to_id)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "send-channel-message",
		Method:      "POST",
		Path:        "/v1/communication/channels/{id}/messages",
		Tags:        tags,
		Summary:     "Send message to channel",
		Description: "Persists a new message (max 4,000 chars) to PostgreSQL and broadcasts `message.created` via Centrifugo to both `<channel_id>` and `<type>:<channel_id>`. Allowed `message_type`: `text` (default) or `file_share` (`system_message` is server-only). Optional `reply_to_id` must be a valid UUID of a non-deleted message in the same channel.",
		Middlewares: messagesMw,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Message content, optional reply target, attachment reference, and JSON metadata.",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.SendMessageRequest{
						ContentText: "Hello team, here is the updated architecture plan.",
						MessageType: "text",
					},
				},
			},
		},
	}, messageCtrl.SendMessageHandler)

	// 8. PATCH /v1/communication/channels/{id}/messages/{msg_id} — Edit message (within 5-minute window)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "edit-channel-message",
		Method:      "PATCH",
		Path:        "/v1/communication/channels/{id}/messages/{msg_id}",
		Tags:        tags,
		Summary:     "Edit message (5-minute window)",
		Description: "Allows the original author (while still a channel member) to edit a non-deleted message within 5 minutes of sending (max 4,000 chars). Preserves the first version in `metadata.original_text` and appends previous versions to `metadata.edit_history`, then broadcasts `message.edited`.",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Updated message text (non-empty, max 4,000 characters).",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.EditMessageRequest{ContentText: "Hello team, updated plan with milestone revisions."},
				},
			},
		},
	}, messageCtrl.EditMessageHandler)

	// 9. DELETE /v1/communication/channels/{id}/messages/{msg_id} — Delete message (soft delete, tombstone)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "delete-channel-message",
		Method:      "DELETE",
		Path:        "/v1/communication/channels/{id}/messages/{msg_id}",
		Tags:        tags,
		Summary:     "Delete message (soft delete tombstone)",
		Description: "Soft-deletes a message (leaving a tombstone record for audit continuity) and broadcasts `message.deleted`. Allowed only for the message author or channel `leader`/`admin`. Idempotent if already deleted.",
		Middlewares: authMw,
	}, messageCtrl.DeleteMessageHandler)

	// 10. POST /v1/communication/channels/{id}/files — Upload file to channel (pdf,xml,docs,.md)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "upload-channel-file",
		Method:      "POST",
		Path:        "/v1/communication/channels/{id}/files",
		Tags:        tags,
		Summary:     "Upload file attachment to channel",
		Description: "Accepts `multipart/form-data` with field `file`. Allowed extensions: `.pdf`, `.xml`, `.doc`, `.docx`, `.md` (max `MAX_FILE_SIZE_BYTES`, default 25 MB). Validates actual byte size, sniffs MIME type, scans via ClamAV (fail-closed in production when `CLAMAV_ADDR` is unset), stores in R2/AWS S3 (or local `./uploads/chat` in development), creates a `file_share` message, and broadcasts `message.created`.",
		Middlewares: filesMw,
	}, fileCtrl.UploadFileHandler)

	// 11. POST /v1/communication/channels/{id}/messages/{msg_id}/reactions — Add reaction
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "add-message-reaction",
		Method:      "POST",
		Path:        "/v1/communication/channels/{id}/messages/{msg_id}/reactions",
		Tags:        tags,
		Summary:     "Add emoji reaction",
		Description: "Adds an emoji reaction (max 64 chars) to a non-deleted message in the channel. Unique per `(message_id, user_id, emoji)` and idempotent if already reacted. Broadcasts `reaction.added`.",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Emoji string to react with (non-empty, max 64 characters).",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.AddReactionRequest{Emoji: "🚀"},
				},
			},
		},
	}, reactionCtrl.AddReactionHandler)

	// 12. DELETE /v1/communication/channels/{id}/messages/{msg_id}/reactions/{reaction_id} — Remove reaction
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "remove-message-reaction",
		Method:      "DELETE",
		Path:        "/v1/communication/channels/{id}/messages/{msg_id}/reactions/{reaction_id}",
		Tags:        tags,
		Summary:     "Remove emoji reaction",
		Description: "Removes a reaction belonging to the authenticated user on the specified message and channel. Returns `403` if another user owns the reaction. Broadcasts `reaction.removed`.",
		Middlewares: authMw,
	}, reactionCtrl.RemoveReactionHandler)

	// 13. POST /v1/communication/channels/{id}/messages/{msg_id}/pin — Pin message
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "pin-channel-message",
		Method:      "POST",
		Path:        "/v1/communication/channels/{id}/messages/{msg_id}/pin",
		Tags:        tags,
		Summary:     "Pin message in channel",
		Description: "Marks a non-deleted message as pinned for quick reference by channel members and broadcasts `message.pinned`.",
		Middlewares: authMw,
	}, pinCtrl.PinMessageHandler)

	// 14. DELETE /v1/communication/channels/{id}/messages/{msg_id}/pin — Unpin message
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "unpin-channel-message",
		Method:      "DELETE",
		Path:        "/v1/communication/channels/{id}/messages/{msg_id}/pin",
		Tags:        tags,
		Summary:     "Unpin message in channel",
		Description: "Removes pinned status from a message in the channel and broadcasts `message.unpinned`.",
		Middlewares: authMw,
	}, pinCtrl.UnpinMessageHandler)

	// 15. GET /v1/communication/channels/{id}/pinned — List pinned messages
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "list-pinned-messages",
		Method:      "GET",
		Path:        "/v1/communication/channels/{id}/pinned",
		Tags:        tags,
		Summary:     "List pinned messages",
		Description: "Returns all non-deleted pinned messages in the channel ordered newest-first, using the partial pinned-message index.",
		Middlewares: authMw,
	}, pinCtrl.ListPinnedMessagesHandler)

	// 16. GET /v1/communication/search?q= — Search messages (channel-scoped or global)
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "search-messages",
		Method:      "GET",
		Path:        "/v1/communication/search",
		Tags:        tags,
		Summary:     "Search messages",
		Description: "Searches non-deleted messages strictly scoped to channels the authenticated user belongs to. Uses PostgreSQL full-text search (`to_tsvector`/`plainto_tsquery` with GIN index). Query params: `q` (required, max 200 chars), optional `channel_id`, `limit` (default `20`, max `100`), `offset` (default `0`).",
		Middlewares: searchMw,
	}, searchCtrl.SearchMessagesHandler)

	// 17. GET /v1/communication/token — Issue Centrifugo connection JWT
	huma.Register(api, huma.Operation{
		Security:    sec,
		OperationID: "get-centrifugo-token",
		Method:      "GET",
		Path:        "/v1/communication/token",
		Tags:        tags,
		Summary:     "Get Centrifugo WebSocket token",
		Description: "Issues a short-lived HMAC-SHA256 connection JWT and `ws_url` for connecting the client to Centrifugo real-time channels. TTL is controlled by `CENTRIFUGO_TOKEN_TTL_SECONDS` (default 3600s).",
		Middlewares: authMw,
	}, centrifugoCtrl.GetCentrifugoTokenHandler)

	// 18. POST /v1/communication/centrifugo/subscribe-proxy — Called by Centrifugo to check channel subscribe permission
	huma.Register(api, huma.Operation{
		OperationID: "centrifugo-subscribe-proxy",
		Method:      "POST",
		Path:        "/v1/communication/centrifugo/subscribe-proxy",
		Tags:        tags,
		Summary:     "Centrifugo subscribe proxy (internal)",
		Description: "Internal webhook called by Centrifugo before allowing a client to subscribe to a channel. Protected by `X-Centrifugo-Proxy-Secret` header (constant-time match against `CENTRIFUGO_PROXY_SECRET`; returns `503` if unset, `401` if invalid). Returns `{\"result\":{}}` for valid members or `{\"error\":{\"code\":1000,...}}` otherwise.",
		Middlewares: huma.Middlewares{
			middleware.CentrifugoProxyAuthHuma(api, centrifugoProxySecret),
		},
		RequestBody: &huma.RequestBody{
			Required:    true,
			Description: "Subscription request payload forwarded by Centrifugo.",
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: dto.CentrifugoSubscribeProxyRequest{
						User:    "123e4567-e89b-12d3-a456-426614174000",
						Channel: "quest:quest-123e4567-e89b-12d3-a456-426614174000",
					},
				},
			},
		},
	}, centrifugoCtrl.CentrifugoSubscribeProxyHandler)
}
