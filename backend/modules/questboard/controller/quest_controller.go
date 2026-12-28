package controller

import (
	"context"
	"errors"
	"net/http"
	"techguild-backend/apperrors"
	paymentprovider "techguild-backend/integrations/paymentprovider"
	paymentssvc "techguild-backend/modules/payments/service"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardsvc "techguild-backend/modules/questboard/service"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/config"
	"techguild-backend/utils"
)

// QuestController holds the quest handlers that need provider/config state —
// today only cancel-with-refund.
type QuestController struct {
	svc questboardsvc.QuestService
}

func NewQuestController(cfg *config.Config, provider paymentprovider.PaymentProvider) *QuestController {
	return &QuestController{
		svc: questboardsvc.NewQuestServiceWithRefund(paymentssvc.NewRefundService(cfg, provider)),
	}
}

// CreateQuestHandler handles the POST /v1/quests endpoint to draft a new quest.
func CreateQuestHandler(ctx context.Context, input *questboarddto.CreateQuestInput) (*questboarddto.CreateQuestOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	questService := questboardsvc.NewQuestService()
	res, err := questService.CreateQuestDraft(clientID, input.Body)
	if err != nil {
		if errors.Is(err, apperrors.ErrOnlyClientAllowed) || errors.Is(err, apperrors.ErrClientNotVerified) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if errors.Is(err, apperrors.ErrUserNotFound) || errors.Is(err, apperrors.ErrInvalidUserID) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.CreateQuestOutput{
		Status: http.StatusCreated,
		Body:   *res,
	}, nil
}

// PublishQuestHandler handles POST /v1/quests/{id}/publish to transition a draft quest to open.
func PublishQuestHandler(ctx context.Context, input *questboarddto.PublishQuestInput) (*questboarddto.PublishQuestOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	questService := questboardsvc.NewQuestService()
	res, err := questService.PublishQuest(clientID, input.ID, input.Body)
	if err != nil {
		if errors.Is(err, apperrors.ErrQuestNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, apperrors.ErrInvalidUserID) || errors.Is(err, apperrors.ErrUserNotFound) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		if errors.Is(err, apperrors.ErrClientFundingRequired) || errors.Is(err, apperrors.ErrQuestNotDraft) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.PublishQuestOutput{
		Status: http.StatusOK,
		Body:   *res,
	}, nil
}

// ListQuestsHandler handles GET /v1/quests with asymmetric tier visibility and cursor pagination.
func ListQuestsHandler(ctx context.Context, input *questboarddto.ListQuestsInput) (*questboarddto.ListQuestsOutput, error) {
	userID, _ := utils.GetUserIDFromHumaContext(ctx)

	questService := questboardsvc.NewQuestService()
	res, err := questService.ListQuests(userID, *input)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &questboarddto.ListQuestsOutput{
		Body: *res,
	}, nil
}

// GetQuestDetailsHandler handles GET /v1/quests/{id} to return full details including milestones and skills.
func GetQuestDetailsHandler(ctx context.Context, input *questboarddto.GetQuestDetailsInput) (*questboarddto.GetQuestDetailsOutput, error) {
	userID, _ := utils.GetUserIDFromHumaContext(ctx)

	questService := questboardsvc.NewQuestService()
	res, err := questService.GetQuestDetails(userID, input.ID)
	if err != nil {
		if errors.Is(err, apperrors.ErrQuestNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, apperrors.ErrQuestNotVisible) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.GetQuestDetailsOutput{
		Body: *res,
	}, nil
}

// RejectQuestHandler handles POST /v1/quests/{id}/reject to cancel a quest
// (client only), refunding every milestone that still holds escrow.
func (c *QuestController) RejectQuestHandler(ctx context.Context, input *questboarddto.RejectQuestInput) (*questboarddto.RejectQuestOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := c.svc.RejectQuest(clientID, input.ID, input.Body)
	if err != nil {
		if errors.Is(err, apperrors.ErrQuestNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, apperrors.ErrOnlyClientCanCancel) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if errors.Is(err, apperrors.ErrQuestLegacyEscrow) || errors.Is(err, apperrors.ErrQuestAlreadyFinished) {
			return nil, huma.Error409Conflict(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.RejectQuestOutput{
		Body: *res,
	}, nil
}

// UpdateQuestHandler handles PATCH /v1/quests/{id} (draft-only partial edit).
func (c *QuestController) UpdateQuestHandler(ctx context.Context, input *questboarddto.UpdateQuestInput) (*questboarddto.UpdateQuestOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := c.svc.UpdateQuest(clientID, input.ID, input.Body)
	if err != nil {
		if errors.Is(err, apperrors.ErrQuestNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, apperrors.ErrQuestNotOwner) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if errors.Is(err, apperrors.ErrQuestNotEditable) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if errors.Is(err, apperrors.ErrInvalidUserID) || errors.Is(err, apperrors.ErrUserNotFound) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.UpdateQuestOutput{Body: *res}, nil
}

// SaveQuestHandler handles POST /v1/quests/{id}/save (bookmark toggle).
func (c *QuestController) SaveQuestHandler(ctx context.Context, input *questboarddto.SaveQuestInput) (*questboarddto.SaveQuestOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := c.svc.SaveQuest(userID, input.ID)
	if err != nil {
		if errors.Is(err, apperrors.ErrQuestNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, apperrors.ErrInvalidUserID) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.SaveQuestOutput{Body: *res}, nil
}

// ListSavedQuestsHandler handles GET /v1/quests/saved.
func (c *QuestController) ListSavedQuestsHandler(ctx context.Context, input *questboarddto.ListSavedQuestsInput) (*questboarddto.ListSavedQuestsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := c.svc.ListSavedQuests(userID, input.Page, input.Limit)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidUserID) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.ListSavedQuestsOutput{Body: *res}, nil
}

// BoardSummaryHandler handles GET /v1/quests/board/summary.
func (c *QuestController) BoardSummaryHandler(ctx context.Context, input *questboarddto.QuestBoardSummaryInput) (*questboarddto.QuestBoardSummaryOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := c.svc.GetBoardSummary(userID)
	if err != nil {
		if errors.Is(err, apperrors.ErrUserNotFound) || errors.Is(err, apperrors.ErrInvalidUserID) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.QuestBoardSummaryOutput{Body: *res}, nil
}

// DeleteQuestHandler handles DELETE /v1/quests/{id} (draft-only).
func (c *QuestController) DeleteQuestHandler(ctx context.Context, input *questboarddto.DeleteQuestInput) (*questboarddto.DeleteQuestOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.svc.DeleteQuest(clientID, input.ID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrQuestNotOwner):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrQuestNotEditable):
			return nil, huma.Error409Conflict(err.Error())
		case errors.Is(err, apperrors.ErrInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.DeleteQuestOutput{Body: *res}, nil
}

// ClientSummaryHandler handles GET /v1/quests/client/summary.
func (c *QuestController) ClientSummaryHandler(ctx context.Context, input *questboarddto.ClientQuestSummaryInput) (*questboarddto.ClientQuestSummaryOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.svc.GetClientSummary(userID)
	if err != nil {
		if errors.Is(err, apperrors.ErrUserNotFound) || errors.Is(err, apperrors.ErrInvalidUserID) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.ClientQuestSummaryOutput{Body: *res}, nil
}

// ListQuestActivityHandler handles GET /v1/quests/activity.
func (c *QuestController) ListQuestActivityHandler(ctx context.Context, input *questboarddto.ListQuestActivityInput) (*questboarddto.ListQuestActivityOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.svc.ListQuestActivity(userID, *input)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidUserID) {
			return nil, huma.Error401Unauthorized(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.ListQuestActivityOutput{Body: *res}, nil
}

// GetQuestActivityHandler handles GET /v1/quests/{id}/activity.
func (c *QuestController) GetQuestActivityHandler(ctx context.Context, input *questboarddto.GetQuestActivityInput) (*questboarddto.GetQuestActivityOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.svc.GetQuestActivity(userID, input.ID, *input)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrQuestNotVisible), errors.Is(err, apperrors.ErrInvalidUserID):
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.GetQuestActivityOutput{Body: *res}, nil
}