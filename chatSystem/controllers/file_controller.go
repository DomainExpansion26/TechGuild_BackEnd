package controllers

import (
	"context"
	"errors"
	"io"

	"techguild-chat/dto"
	"techguild-chat/services"
	"techguild-chat/utils"

	"github.com/danielgtaylor/huma/v2"
)

type FileController struct {
	fileService services.FileService
}

func NewFileController(fileService services.FileService) *FileController {
	return &FileController{
		fileService: fileService,
	}
}

// UploadFileHandler handles POST /v1/communication/channels/{id}/files via multipart form
func (c *FileController) UploadFileHandler(ctx context.Context, input *dto.UploadFileInput) (*dto.UploadFileOutput, error) {
	userUUID, err := utils.GetUserUUIDFromContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("Unauthorized: user ID missing or invalid")
	}

	form := input.RawBody.Data()
	if form == nil {
		return nil, huma.Error400BadRequest("No file uploaded. Please provide a file in form field 'file'")
	}

	file := form.File
	if file.Filename == "" {
		return nil, huma.Error400BadRequest("No file uploaded. Please provide a file in form field 'file'")
	}

	maxBytes := c.fileService.MaxFileSizeBytes()
	if maxBytes > 0 && file.Size > maxBytes {
		return nil, huma.Error400BadRequest(utils.ErrFileSizeExceeded.Error())
	}

	content, err := readUploadContentLimited(file, maxBytes)
	if err != nil {
		if errors.Is(err, utils.ErrFileSizeExceeded) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, internalServerError(err)
	}

	res, err := c.fileService.UploadFileContent(ctx, userUUID, input.ID, file.Filename, content, int64(len(content)), file.ContentType)
	if err != nil {
		if err == services.ErrNotChannelMember {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if err == services.ErrChannelNotFound {
			return nil, huma.Error404NotFound(err.Error())
		}
		if err == services.ErrChannelClosed {
			return nil, huma.Error409Conflict(err.Error())
		}
		if errors.Is(err, utils.ErrFileTypeNotAllowed) || errors.Is(err, utils.ErrFileSizeExceeded) || errors.Is(err, utils.ErrEmptyFile) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return nil, internalServerError(err)
	}

	return &dto.UploadFileOutput{Body: *res}, nil
}

func readUploadContentLimited(r io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return io.ReadAll(r)
	}
	content, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > maxBytes {
		return nil, utils.ErrFileSizeExceeded
	}
	return content, nil
}
