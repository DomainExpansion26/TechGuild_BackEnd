package dto

import (
	"time"

	"github.com/danielgtaylor/huma/v2"
)

const (
	HelpTicketStatusPending  = "Pending"
	HelpTicketStatusResolved = "Resolved"
	HelpTicketStatusClosed   = "Closed"
)

type CreateHelpTicketForm struct {
	Subject     string          `form:"subject" required:"true" minLength:"1" pattern:"^ *[\\p{L}\\p{N}?,()\"'!%&@\\[\\]:+/*.-]([\\p{L}\\p{N} ?,()\"'!%&@\\[\\]:+/*.-]{0,48}[\\p{L}\\p{N}?,()\"'!%&@\\[\\]:+/*.-])? *$" patternDescription:"1 to 50 trimmed characters containing only letters, digits, spaces and ? , ( ) \" ' ! % & @ [ ] : + - / * . punctuation" doc:"Ticket subject (trimmed, max 50 characters)" example:"Payment issue with milestone"`
	Description string          `form:"description" required:"true" minLength:"1" pattern:"^ *[\\p{L}\\p{N}?,()\"'!%&@\\[\\]:+/*.-]([\\p{L}\\p{N} ?,()\"'!%&@\\[\\]:+/*.-]{0,198}[\\p{L}\\p{N}?,()\"'!%&@\\[\\]:+/*.-])? *$" patternDescription:"1 to 200 trimmed characters containing only letters, digits, spaces and ? , ( ) \" ' ! % & @ [ ] : + - / * . punctuation" doc:"Ticket description (trimmed, max 200 characters)" example:"My milestone payment is still showing as pending."`
	Files       []huma.FormFile `form:"files" required:"false" doc:"Optional attachments (up to 5 files; PNG, JPG, JPEG, PDF, or DOCX; max 2MB each)"`
	File        []huma.FormFile `form:"file" required:"false" doc:"Alias for files; accepts one or more attachments"`
	Attachments []huma.FormFile `form:"attachments" required:"false" doc:"Alias for files; accepts one or more attachments"`
}

type CreateHelpTicketInput struct {
	RawBody huma.MultipartFormFiles[CreateHelpTicketForm]
}

type CreateHelpTicketResponse struct {
	Message     string    `json:"message" example:"Ticket created successfully"`
	ID          string    `json:"id"`
	SrNo        int64     `json:"sr_no" example:"1"`
	Subject     string    `json:"subject" example:"Payment issue with milestone"`
	Description string    `json:"description" example:"My milestone payment is still showing as pending."`
	Status      string    `json:"status" enum:"Pending,Resolved,Closed" example:"Pending"`
	CreatedAt   time.Time `json:"created_at"`
}

type CreateHelpTicketOutput struct {
	Status int `json:"-" huma:"status:201"`
	Body   CreateHelpTicketResponse
}

type HelpTicketListItem struct {
	SrNo    int64  `json:"sr_no" example:"1"`
	Subject string `json:"subject" example:"Payment issue with milestone"`
	Status  string `json:"status" enum:"Pending,Resolved,Closed" example:"Pending"`
}

type ListHelpTicketsInput struct {
	Page  int `query:"page" default:"1" minimum:"1"`
	Limit int `query:"limit" default:"6" minimum:"1" maximum:"6" doc:"Items per page (maximum 6)"`
}

type ListHelpTicketsResponse struct {
	Tickets    []HelpTicketListItem `json:"tickets"`
	Total      int64                `json:"total"`
	Page       int                  `json:"page"`
	Limit      int                  `json:"limit"`
	TotalPages int                  `json:"total_pages"`
	HasMore    bool                 `json:"has_more"`
}

type ListHelpTicketsOutput struct {
	Body ListHelpTicketsResponse
}

type GetHelpTicketInput struct {
	TID string `path:"tid" pattern:"^[1-9][0-9]*$" maxLength:"19" doc:"Ticket serial number"`
}

type GetHelpTicketResponse struct {
	Description string `json:"description" example:"My milestone payment is still showing as pending."`
}

type GetHelpTicketOutput struct {
	Body GetHelpTicketResponse
}

type CreateHelpFeedbackBody struct {
	Stars    float64 `json:"stars" required:"true" minimum:"0" maximum:"5" multipleOf:"0.5" doc:"Rating from 0 to 5 in increments of 0.5" example:"4.5"`
	Feedback string  `json:"feedback" required:"true" minLength:"1" pattern:"^ *[\\p{L}\\p{N}?,()\"'!%&@\\[\\]:+/*.-]([\\p{L}\\p{N} ?,()\"'!%&@\\[\\]:+/*.-]{0,198}[\\p{L}\\p{N}?,()\"'!%&@\\[\\]:+/*.-])? *$" patternDescription:"1 to 200 trimmed characters containing only letters, digits, spaces and ? , ( ) \" ' ! % & @ [ ] : + - / * . punctuation" doc:"Feedback text (trimmed, max 200 characters)" example:"Great support experience, thank you!"`
}

type CreateHelpFeedbackInput struct {
	Body CreateHelpFeedbackBody
}

type CreateHelpFeedbackResponse struct {
	Message   string    `json:"message" example:"Feedback submitted successfully"`
	ID        string    `json:"id"`
	Stars     float64   `json:"stars" example:"4.5"`
	Feedback  string    `json:"feedback" example:"Great support experience, thank you!"`
	CreatedAt time.Time `json:"created_at"`
}

type CreateHelpFeedbackOutput struct {
	Status int `json:"-" huma:"status:201"`
	Body   CreateHelpFeedbackResponse
}

type AdminListHelpFeedbackInput struct {
	Page  int `query:"page" default:"1" minimum:"1"`
	Limit int `query:"limit" default:"10" minimum:"1" maximum:"10" doc:"Items per page (maximum 10)"`
}

type HelpFeedbackUser struct {
	ID        string `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Name      string `json:"name"`
	Email     string `json:"email"`
}

type AdminHelpFeedbackItem struct {
	ID        string           `json:"id"`
	User      HelpFeedbackUser `json:"user"`
	Stars     float64          `json:"stars" example:"4.5"`
	Feedback  string           `json:"feedback"`
	CreatedAt time.Time        `json:"created_at"`
}

type AdminListHelpFeedbackResponse struct {
	Feedback   []AdminHelpFeedbackItem `json:"feedback"`
	Total      int64                   `json:"total"`
	Page       int                     `json:"page"`
	Limit      int                     `json:"limit"`
	TotalPages int                     `json:"total_pages"`
	HasMore    bool                    `json:"has_more"`
}

type AdminListHelpFeedbackOutput struct {
	Body AdminListHelpFeedbackResponse
}

type AdminListHelpTicketsInput struct {
	Page  int `query:"page" default:"1" minimum:"1"`
	Limit int `query:"limit" default:"6" minimum:"1" maximum:"6" doc:"Items per page (maximum 6)"`
}

type AdminListHelpTicketsResponse = ListHelpTicketsResponse

type AdminListHelpTicketsOutput struct {
	Body AdminListHelpTicketsResponse
}

type HelpAttachmentResponse struct {
	ID            string    `json:"id"`
	FileName      string    `json:"file_name"`
	FileURL       string    `json:"file_url"`
	FileType      string    `json:"file_type" example:"pdf"`
	FileSizeBytes int64     `json:"file_size_bytes"`
	CreatedAt     time.Time `json:"created_at"`
}

type AdminGetHelpTicketInput struct {
	TID string `path:"tid" pattern:"^[1-9][0-9]*$" maxLength:"19" doc:"Ticket serial number"`
}

type AdminGetHelpTicketResponse struct {
	Description string                   `json:"description"`
	Files       []HelpAttachmentResponse `json:"files"`
	Attachments []HelpAttachmentResponse `json:"attachments"`
}

type AdminGetHelpTicketOutput struct {
	Body AdminGetHelpTicketResponse
}

type UpdateHelpTicketStatusBody struct {
	Status string `json:"status" required:"true" enum:"Resolved,Pending,Closed" doc:"Allowed values: Resolved, Pending, Closed" example:"Resolved"`
}

type UpdateHelpTicketStatusInput struct {
	TID  string `path:"tid" pattern:"^[1-9][0-9]*$" maxLength:"19" doc:"Ticket serial number"`
	Body UpdateHelpTicketStatusBody
}

type UpdateHelpTicketStatusResponse struct {
	Message string `json:"message" example:"Ticket status updated successfully"`
	SrNo    int64  `json:"sr_no" example:"1"`
	Status  string `json:"status" enum:"Pending,Resolved,Closed" example:"Resolved"`
}

type UpdateHelpTicketStatusOutput struct {
	Body UpdateHelpTicketStatusResponse
}
