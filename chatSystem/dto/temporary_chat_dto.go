package dto

import "time"

// StartTemporaryChatRequest asks the server to start or return the client-owned pre-hire chat.
type StartTemporaryChatRequest struct {
	ApplicationID string `json:"application_id" required:"true" doc:"Quest application UUID" example:"123e4567-e89b-12d3-a456-426614174000"`
}

type StartTemporaryChatInput struct {
	Body StartTemporaryChatRequest `required:"true"`
}

type StartTemporaryChatOutput struct {
	Body ChannelDetailResponse
}

// EndTemporaryChatResponse is returned when a temporary pre-hire chat is ended.
type EndTemporaryChatResponse struct {
	ChannelID string    `json:"channel_id"`
	EndedAt   time.Time `json:"ended_at"`
	Message   string    `json:"message"`
}

type EndTemporaryChatInput struct {
	ID string `path:"id" doc:"Temporary channel ID" required:"true"`
}

type EndTemporaryChatOutput struct {
	Body EndTemporaryChatResponse
}
