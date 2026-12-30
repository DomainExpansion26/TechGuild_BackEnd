package controller

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/apperrors"
	helpdto "techguild-backend/modules/helpandsupport/dto"
	helpsvc "techguild-backend/modules/helpandsupport/service"
	"techguild-backend/utils"
)

type HelpSupportController struct {
	service *helpsvc.HelpSupportService
}

func NewHelpSupportController() *HelpSupportController {
	return &HelpSupportController{service: helpsvc.NewHelpSupportService()}
}

func NewHelpSupportControllerWithService(service *helpsvc.HelpSupportService) *HelpSupportController {
	return &HelpSupportController{service: service}
}

func mapHelpSupportError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, apperrors.ErrHelpTicketNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, apperrors.ErrRateLimited):
		return huma.Error429TooManyRequests(err.Error())
	case errors.Is(err, apperrors.ErrHelpInvalidInput),
		errors.Is(err, apperrors.ErrHelpInvalidStatus),
		errors.Is(err, apperrors.ErrHelpInvalidStars),
		errors.Is(err, apperrors.ErrHelpTooManyFiles),
		errors.Is(err, apperrors.ErrHelpFileTooLarge),
		errors.Is(err, apperrors.ErrHelpInvalidFileType),
		errors.Is(err, apperrors.ErrHelpInvalidTicketID),
		errors.Is(err, apperrors.ErrInvalidFileType),
		errors.Is(err, apperrors.ErrInvalidUserID):
		return huma.Error400BadRequest(err.Error())
	default:
		return huma.Error500InternalServerError("failed to process help and support request")
	}
}

func (c *HelpSupportController) CreateTicketHandler(ctx context.Context, input *helpdto.CreateHelpTicketInput) (*helpdto.CreateHelpTicketOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	form := input.RawBody.Data()
	files := make([]helpsvc.UploadFile, 0, len(form.Files)+len(form.File)+len(form.Attachments))
	appendFiles := func(items []huma.FormFile) {
		for _, item := range items {
			if item.File == nil {
				continue
			}
			files = append(files, helpsvc.UploadFile{
				File:     item.File,
				Filename: item.Filename,
				Size:     item.Size,
			})
		}
	}
	appendFiles(form.Files)
	appendFiles(form.File)
	appendFiles(form.Attachments)
	defer func() {
		for _, file := range files {
			if file.File != nil {
				_ = file.File.Close()
			}
		}
	}()

	res, err := c.service.CreateTicket(ctx, userID, helpsvc.CreateTicketInput{
		Subject:     form.Subject,
		Description: form.Description,
		Files:       files,
	})
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.CreateHelpTicketOutput{Status: http.StatusCreated, Body: *res}, nil
}

func (c *HelpSupportController) ListTicketsHandler(ctx context.Context, input *helpdto.ListHelpTicketsInput) (*helpdto.ListHelpTicketsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.service.ListTickets(ctx, userID, input.Page, input.Limit)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.ListHelpTicketsOutput{Body: *res}, nil
}

func (c *HelpSupportController) GetTicketHandler(ctx context.Context, input *helpdto.GetHelpTicketInput) (*helpdto.GetHelpTicketOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.service.GetTicketDescription(ctx, userID, input.TID)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.GetHelpTicketOutput{Body: *res}, nil
}

func (c *HelpSupportController) CreateFeedbackHandler(ctx context.Context, input *helpdto.CreateHelpFeedbackInput) (*helpdto.CreateHelpFeedbackOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := c.service.CreateFeedback(ctx, userID, input.Body.Stars, input.Body.Feedback)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.CreateHelpFeedbackOutput{Status: http.StatusCreated, Body: *res}, nil
}

func (c *HelpSupportController) AdminListFeedbackHandler(ctx context.Context, input *helpdto.AdminListHelpFeedbackInput) (*helpdto.AdminListHelpFeedbackOutput, error) {
	res, err := c.service.AdminListFeedback(ctx, input.Page, input.Limit)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.AdminListHelpFeedbackOutput{Body: *res}, nil
}

func (c *HelpSupportController) AdminListTicketsHandler(ctx context.Context, input *helpdto.AdminListHelpTicketsInput) (*helpdto.AdminListHelpTicketsOutput, error) {
	res, err := c.service.AdminListTickets(ctx, input.Page, input.Limit)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.AdminListHelpTicketsOutput{Body: *res}, nil
}

func (c *HelpSupportController) AdminGetTicketHandler(ctx context.Context, input *helpdto.AdminGetHelpTicketInput) (*helpdto.AdminGetHelpTicketOutput, error) {
	res, err := c.service.AdminGetTicket(ctx, input.TID)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.AdminGetHelpTicketOutput{Body: *res}, nil
}

func (c *HelpSupportController) AdminUpdateTicketStatusHandler(ctx context.Context, input *helpdto.UpdateHelpTicketStatusInput) (*helpdto.UpdateHelpTicketStatusOutput, error) {
	res, err := c.service.AdminUpdateTicketStatus(ctx, input.TID, input.Body.Status)
	if err != nil {
		return nil, mapHelpSupportError(err)
	}
	return &helpdto.UpdateHelpTicketStatusOutput{Body: *res}, nil
}
