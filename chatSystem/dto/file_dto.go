package dto

import (
	"github.com/danielgtaylor/huma/v2"
)

// UploadFileForm represents a multipart form file upload
type UploadFileForm struct {
	File huma.FormFile `form:"file" required:"true" doc:"The file to upload (allowed: .pdf, .xml, .doc, .docx, .md)"`
}

type UploadFileInput struct {
	ID      string `path:"id" doc:"Channel ID" required:"true"`
	RawBody huma.MultipartFormFiles[UploadFileForm]
}

// UploadFileResponse returned when a file is uploaded to the channel
type UploadFileResponse struct {
	MessageID   string          `json:"message_id"`
	FileName    string          `json:"file_name"`
	FileURL     string          `json:"file_url"`
	FileSize    int64           `json:"file_size"`
	ContentType string          `json:"content_type"`
	Message     MessageResponse `json:"message"`
}

type UploadFileOutput struct {
	Body UploadFileResponse
}
