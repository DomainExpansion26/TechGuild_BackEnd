package controller

import (
	"context"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardsvc "techguild-backend/modules/questboard/service"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/utils"
)

// UploadMilestoneAttachmentHandler accepts a multipart file (PDF or image) and
// attaches it to a milestone.
func UploadMilestoneAttachmentHandler(ctx context.Context, input *questboarddto.UploadMilestoneAttachmentInput) (*questboarddto.UploadMilestoneAttachmentOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()
	file := form.File

	res, err := questboardsvc.NewMilestoneAttachmentService().Upload(
		userID, input.QuestID, input.MilestoneID, file, file.Filename, file.Size,
	)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}

	out := &questboarddto.UploadMilestoneAttachmentOutput{}
	out.Status = 201
	out.Body = *res
	return out, nil
}

func ListMilestoneAttachmentsHandler(ctx context.Context, input *questboarddto.ListMilestoneAttachmentsInput) (*questboarddto.ListMilestoneAttachmentsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := questboardsvc.NewMilestoneAttachmentService().List(userID, input.QuestID, input.MilestoneID)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &questboarddto.ListMilestoneAttachmentsOutput{Body: *res}, nil
}

func DeleteMilestoneAttachmentHandler(ctx context.Context, input *questboarddto.DeleteMilestoneAttachmentInput) (*questboarddto.DeleteMilestoneAttachmentOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := questboardsvc.NewMilestoneAttachmentService().Delete(userID, input.QuestID, input.MilestoneID, input.AttachmentID)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &questboarddto.DeleteMilestoneAttachmentOutput{Body: *res}, nil
}
