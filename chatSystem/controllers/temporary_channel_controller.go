package controllers

import (
	"context"
	"errors"

	"techguild-chat/dto"
	"techguild-chat/services"
	"techguild-chat/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

type TemporaryChannelController struct {
	service services.TemporaryChannelService
}

func NewTemporaryChannelController(service services.TemporaryChannelService) *TemporaryChannelController {
	return &TemporaryChannelController{service: service}
}

func temporaryChatError(err error) error {
	switch {
	case errors.Is(err, services.ErrTemporaryChatForbidden):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, services.ErrTemporaryChatNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, services.ErrTemporaryChatNotEligible), errors.Is(err, services.ErrTemporaryChatEnded):
		return huma.Error409Conflict(err.Error())
	default:
		return internalServerError(err)
	}
}

// StartTemporaryChatHandler handles POST /v1/communication/temporary-chats.
func (c *TemporaryChannelController) StartTemporaryChatHandler(ctx context.Context, input *dto.StartTemporaryChatInput) (*dto.StartTemporaryChatOutput, error) {
	userUUID, err := utils.GetUserUUIDFromContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("Unauthorized: user ID missing or invalid")
	}
	applicationID, err := uuid.Parse(input.Body.ApplicationID)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid application ID format")
	}
	res, err := c.service.StartTemporaryChat(ctx, userUUID, applicationID)
	if err != nil {
		return nil, temporaryChatError(err)
	}
	return &dto.StartTemporaryChatOutput{Body: *res}, nil
}

// EndTemporaryChatHandler handles POST /v1/communication/channels/{id}/end.
func (c *TemporaryChannelController) EndTemporaryChatHandler(ctx context.Context, input *dto.EndTemporaryChatInput) (*dto.EndTemporaryChatOutput, error) {
	userUUID, err := utils.GetUserUUIDFromContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("Unauthorized: user ID missing or invalid")
	}
	res, err := c.service.EndTemporaryChat(ctx, userUUID, input.ID)
	if err != nil {
		return nil, temporaryChatError(err)
	}
	return &dto.EndTemporaryChatOutput{Body: *res}, nil
}
