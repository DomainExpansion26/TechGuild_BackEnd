package controller

import (
	"context"
	"errors"
	"net/http"
	"techguild-backend/apperrors"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardsvc "techguild-backend/modules/questboard/service"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/utils"
)

func ApplyQuestHandler(ctx context.Context, input *questboarddto.ApplyQuestInput) (*questboarddto.ApplyQuestOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().ApplyToQuest(userID, input.ID, input.Body)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound), errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrFreelancerOnly),
			errors.Is(err, apperrors.ErrCannotApplyOwnQuest),
			errors.Is(err, apperrors.ErrFreelancerRankInsufficient),
			errors.Is(err, apperrors.ErrFreelancerNotVerified):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrAlreadyApplied),
			errors.Is(err, apperrors.ErrQuestNotOpenForApplications):
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.ApplyQuestOutput{Status: http.StatusCreated, Body: *res}, nil
}

func ListApplicationsHandler(ctx context.Context, input *questboarddto.ListApplicationsInput) (*questboarddto.ListApplicationsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}

	page := input.Page
	limit := input.Limit

	if page < 1 {
		page = 1
	}

	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	res, err := questboardsvc.NewQuestApplicationService().ListApplications(userID, input.ID, input.Status, input.Search, page, limit)
	if err != nil {
		if errors.Is(err, apperrors.ErrQuestNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &questboarddto.ListApplicationsOutput{Body: *res}, nil
}

func GetApplicationHandler(ctx context.Context, input *questboarddto.GetApplicationInput) (*questboarddto.GetApplicationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().GetApplication(userID, input.ID, input.ApplicationID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound), errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrNotApplicationOwner):
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.GetApplicationOutput{Body: *res}, nil
}

func ReviseApplicationHandler(ctx context.Context, input *questboarddto.ReviseApplicationInput) (*questboarddto.ReviseApplicationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().ReviseApplication(userID, input.ID, input.ApplicationID, input.Body)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound), errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrNotApplicationOwner):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrApplicationNotEditable):
			return nil, huma.Error409Conflict(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.ReviseApplicationOutput{Body: *res}, nil
}

func ShortlistApplicationHandler(ctx context.Context, input *questboarddto.ShortlistApplicationInput) (*questboarddto.ShortlistApplicationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().ShortlistApplication(userID, input.ID, input.ApplicationID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound), errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrOnlyClientCanReview):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrApplicationNotShortlistable):
			return nil, huma.Error409Conflict(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.ShortlistApplicationOutput{Body: *res}, nil
}

func AcceptApplicationHandler(ctx context.Context, input *questboarddto.AcceptApplicationInput) (*questboarddto.AcceptApplicationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().AcceptApplication(userID, input.ID, input.ApplicationID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound), errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrOnlyClientCanReview):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrApplicationNotPending),
			errors.Is(err, apperrors.ErrQuestNotOpenForApplications):
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.AcceptApplicationOutput{Status: http.StatusOK, Body: *res}, nil
}

func RejectApplicationHandler(ctx context.Context, input *questboarddto.RejectApplicationInput) (*questboarddto.RejectApplicationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().RejectApplication(userID, input.ID, input.ApplicationID, input.Body.Reason)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrQuestNotFound), errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrOnlyClientCanReview):
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.RejectApplicationOutput{Body: *res}, nil
}

func WithdrawApplicationHandler(ctx context.Context, input *questboarddto.WithdrawApplicationInput) (*questboarddto.WithdrawApplicationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().WithdrawApplication(userID, input.ID, input.ApplicationID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrApplicationNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrNotApplicationOwner):
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.WithdrawApplicationOutput{Body: *res}, nil
}

func MyWorkHandler(ctx context.Context, input *questboarddto.MyWorkInput) (*questboarddto.MyWorkOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("not authenticated")
	}
	res, err := questboardsvc.NewQuestApplicationService().MyWork(userID, input.Status)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &questboarddto.MyWorkOutput{Body: *res}, nil
}
