package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	cloudinary "techguild-backend/integrations/cloudinary"
	"techguild-backend/models"
	helpdto "techguild-backend/modules/helpandsupport/dto"
	helprepo "techguild-backend/modules/helpandsupport/repository"
	"techguild-backend/utils"
)

const (
	MaxHelpTicketFiles         = 5
	HelpTicketRateLimit        = 3
	HelpFeedbackRateLimit      = 3
	HelpRateLimitWindow        = 5 * time.Minute
	HelpTicketMaxPerPage       = 6
	AdminHelpFeedbackPerPage   = 10
	helpRateLimitReleaseTime   = 2 * time.Second
	helpRateLimitKeyPrefix     = "help:"
	helpRateLimitScopeTicket   = "ticket"
	helpRateLimitScopeFeedback = "feedback"
)

type HelpFileUploader interface {
	Upload(file multipart.File, filename string) (fileURL, publicID, resourceType string, err error)
	Delete(publicID, resourceType string) error
}

type cloudinaryHelpUploader struct{}

func (cloudinaryHelpUploader) Upload(file multipart.File, filename string) (string, string, string, error) {
	return cloudinary.UploadHelpTicketAttachment(file, filename)
}

func (cloudinaryHelpUploader) Delete(publicID, resourceType string) error {
	return cloudinary.DeleteFromCloudinary(publicID, resourceType)
}

type UploadFile struct {
	File     multipart.File
	Filename string
	Size     int64
}

type CreateTicketInput struct {
	Subject     string
	Description string
	Files       []UploadFile
}

type HelpSupportService struct {
	repo     helprepo.HelpSupportRepository
	uploader HelpFileUploader
	redis    *redis.Client
}

func NewHelpSupportService() *HelpSupportService {
	return NewHelpSupportServiceWith(
		helprepo.NewHelpSupportRepository(),
		cloudinaryHelpUploader{},
		postgres.RedisDB,
	)
}

func NewHelpSupportServiceWith(repo helprepo.HelpSupportRepository, uploader HelpFileUploader, rdb *redis.Client) *HelpSupportService {
	return &HelpSupportService{
		repo:     repo,
		uploader: uploader,
		redis:    rdb,
	}
}

func sanitizeHelpFileName(filename string) string {
	base := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." || base == "/" {
		return "file"
	}
	for _, r := range base {
		if r < 32 || r == 127 {
			return "file"
		}
	}
	if utf8.RuneCountInString(base) > 255 {
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		allowedStem := 255 - utf8.RuneCountInString(ext)
		if allowedStem < 1 {
			ext = ""
			allowedStem = 255
		}
		runes := []rune(stem)
		if len(runes) > allowedStem {
			runes = runes[:allowedStem]
		}
		base = string(runes) + ext
	}
	return base
}

func classifyHelpFile(filename string, size int64) (string, string, error) {
	if size <= 0 || size > utils.MaxUploadBytes {
		return "", "", apperrors.ErrHelpFileTooLarge
	}
	base := sanitizeHelpFileName(filename)
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".pdf", ".docx":
		return base, strings.TrimPrefix(ext, "."), nil
	default:
		return "", "", apperrors.ErrHelpInvalidFileType
	}
}

func parseTicketSerial(tid string) (int64, error) {
	serial, err := strconv.ParseInt(strings.TrimSpace(tid), 10, 64)
	if err != nil || serial <= 0 {
		return 0, apperrors.ErrHelpInvalidTicketID
	}
	return serial, nil
}

func helpPagination(page, limit, maxLimit, defaultLimit int) (int, int, int) {
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return page, limit, (page - 1) * limit
}

func (s *HelpSupportService) reserveRateLimit(ctx context.Context, scope, userID string, limit int) (func(), error) {
	if s.redis == nil {
		return func() {}, nil
	}
	key := helpRateLimitKeyPrefix + scope + ":" + userID
	count, err := s.redis.Incr(ctx, key).Result()
	if err != nil {
		log.Printf("help %s rate limit incr error (failing open): %v", scope, err)
		return func() {}, nil
	}
	if count == 1 {
		if err := s.redis.Expire(ctx, key, HelpRateLimitWindow).Err(); err != nil {
			log.Printf("help %s rate limit expire error: %v", scope, err)
		}
	}
	if count > int64(limit) {
		if err := s.redis.Decr(ctx, key).Err(); err != nil {
			log.Printf("help %s rate limit rollback error: %v", scope, err)
		}
		return nil, fmt.Errorf("%w: too many %s requests; please try again later", apperrors.ErrRateLimited, scope)
	}
	release := func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), helpRateLimitReleaseTime)
		defer cancel()
		current, err := s.redis.Get(releaseCtx, key).Int()
		if err != nil {
			return
		}
		if current > 0 {
			if err := s.redis.Decr(releaseCtx, key).Err(); err != nil {
				log.Printf("help %s rate limit release error: %v", scope, err)
			}
		}
	}
	return release, nil
}

func (s *HelpSupportService) CreateTicket(ctx context.Context, userIDStr string, req CreateTicketInput) (*helpdto.CreateHelpTicketResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}

	subject := strings.TrimSpace(req.Subject)
	description := strings.TrimSpace(req.Description)
	if len(req.Files) > MaxHelpTicketFiles {
		return nil, apperrors.ErrHelpTooManyFiles
	}

	type preparedFile struct {
		file     UploadFile
		fileName string
		fileType string
	}
	prepared := make([]preparedFile, 0, len(req.Files))
	for _, file := range req.Files {
		if file.File == nil {
			return nil, fmt.Errorf("%w: file is empty", apperrors.ErrHelpInvalidInput)
		}
		name, kind, err := classifyHelpFile(file.Filename, file.Size)
		if err != nil {
			return nil, err
		}
		prepared = append(prepared, preparedFile{file: file, fileName: name, fileType: kind})
	}

	release, err := s.reserveRateLimit(ctx, helpRateLimitScopeTicket, userIDStr, HelpTicketRateLimit)
	if err != nil {
		return nil, err
	}
	succeeded := false
	defer func() {
		if !succeeded {
			release()
		}
	}()

	type uploadedFile struct {
		fileURL      string
		publicID     string
		resourceType string
		fileName     string
		fileType     string
		size         int64
	}
	uploaded := make([]uploadedFile, 0, len(prepared))
	cleanupUploads := func() {
		for _, u := range uploaded {
			if err := s.uploader.Delete(u.publicID, u.resourceType); err != nil {
				log.Printf("help ticket attachment cleanup error: %v", err)
			}
		}
	}

	for _, p := range prepared {
		fileURL, publicID, resourceType, err := s.uploader.Upload(p.file.File, p.fileName)
		if err != nil {
			cleanupUploads()
			return nil, err
		}
		uploaded = append(uploaded, uploadedFile{
			fileURL:      fileURL,
			publicID:     publicID,
			resourceType: resourceType,
			fileName:     p.fileName,
			fileType:     p.fileType,
			size:         p.file.Size,
		})
	}

	ticket := &models.HelpTicket{
		UserID:      userID,
		Subject:     subject,
		Description: description,
		Status:      models.HelpTicketStatusPending,
	}
	attachments := make([]models.HelpTicketAttachment, 0, len(uploaded))
	for _, u := range uploaded {
		attachments = append(attachments, models.HelpTicketAttachment{
			FileName:      u.fileName,
			FileURL:       u.fileURL,
			PublicID:      u.publicID,
			ResourceType:  u.resourceType,
			FileType:      u.fileType,
			FileSizeBytes: u.size,
		})
	}
	if err := s.repo.CreateTicketWithAttachments(ctx, ticket, attachments); err != nil {
		cleanupUploads()
		return nil, err
	}
	succeeded = true

	return &helpdto.CreateHelpTicketResponse{
		Message:     "Ticket created successfully",
		ID:          ticket.ID.String(),
		SrNo:        ticket.SerialNo,
		Subject:     ticket.Subject,
		Description: ticket.Description,
		Status:      string(ticket.Status),
		CreatedAt:   ticket.CreatedAt,
	}, nil
}

func toHelpTicketListItem(ticket *models.HelpTicket) helpdto.HelpTicketListItem {
	return helpdto.HelpTicketListItem{
		SrNo:    ticket.SerialNo,
		Subject: ticket.Subject,
		Status:  string(ticket.Status),
	}
}

func buildHelpTicketListResponse(tickets []models.HelpTicket, total int64, page, limit int) *helpdto.ListHelpTicketsResponse {
	items := make([]helpdto.HelpTicketListItem, 0, len(tickets))
	for i := range tickets {
		items = append(items, toHelpTicketListItem(&tickets[i]))
	}
	totalPages := int((total + int64(limit) - 1) / int64(limit))
	return &helpdto.ListHelpTicketsResponse{
		Tickets:    items,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
		HasMore:    int64(page*limit) < total,
	}
}

func (s *HelpSupportService) ListTickets(ctx context.Context, userIDStr string, page, limit int) (*helpdto.ListHelpTicketsResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	page, limit, offset := helpPagination(page, limit, HelpTicketMaxPerPage, HelpTicketMaxPerPage)
	tickets, total, err := s.repo.ListTicketsByUser(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	return buildHelpTicketListResponse(tickets, total, page, limit), nil
}

func (s *HelpSupportService) GetTicketDescription(ctx context.Context, userIDStr, tid string) (*helpdto.GetHelpTicketResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	serial, err := parseTicketSerial(tid)
	if err != nil {
		return nil, err
	}
	ticket, err := s.repo.FindTicketBySerialAndUser(ctx, serial, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrHelpTicketNotFound
		}
		return nil, err
	}
	return &helpdto.GetHelpTicketResponse{Description: ticket.Description}, nil
}

func (s *HelpSupportService) CreateFeedback(ctx context.Context, userIDStr string, stars float64, feedbackText string) (*helpdto.CreateHelpFeedbackResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, apperrors.ErrInvalidUserID
	}
	feedbackText = strings.TrimSpace(feedbackText)

	release, err := s.reserveRateLimit(ctx, helpRateLimitScopeFeedback, userIDStr, HelpFeedbackRateLimit)
	if err != nil {
		return nil, err
	}
	succeeded := false
	defer func() {
		if !succeeded {
			release()
		}
	}()

	feedback := &models.HelpFeedback{
		UserID:   userID,
		Stars:    stars,
		Feedback: feedbackText,
	}
	if err := s.repo.CreateFeedback(ctx, feedback); err != nil {
		return nil, err
	}
	succeeded = true

	return &helpdto.CreateHelpFeedbackResponse{
		Message:   "Feedback submitted successfully",
		ID:        feedback.ID.String(),
		Stars:     feedback.Stars,
		Feedback:  feedback.Feedback,
		CreatedAt: feedback.CreatedAt,
	}, nil
}

func (s *HelpSupportService) AdminListTickets(ctx context.Context, page, limit int) (*helpdto.AdminListHelpTicketsResponse, error) {
	page, limit, offset := helpPagination(page, limit, HelpTicketMaxPerPage, HelpTicketMaxPerPage)
	tickets, total, err := s.repo.ListAllTickets(ctx, limit, offset)
	if err != nil {
		return nil, err
	}
	return buildHelpTicketListResponse(tickets, total, page, limit), nil
}

func toHelpAttachmentResponse(a *models.HelpTicketAttachment) helpdto.HelpAttachmentResponse {
	return helpdto.HelpAttachmentResponse{
		ID:            a.ID.String(),
		FileName:      a.FileName,
		FileURL:       a.FileURL,
		FileType:      a.FileType,
		FileSizeBytes: a.FileSizeBytes,
		CreatedAt:     a.CreatedAt,
	}
}

func (s *HelpSupportService) AdminGetTicket(ctx context.Context, tid string) (*helpdto.AdminGetHelpTicketResponse, error) {
	serial, err := parseTicketSerial(tid)
	if err != nil {
		return nil, err
	}
	ticket, err := s.repo.FindTicketBySerial(ctx, serial)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrHelpTicketNotFound
		}
		return nil, err
	}
	files := make([]helpdto.HelpAttachmentResponse, 0, len(ticket.Attachments))
	for i := range ticket.Attachments {
		files = append(files, toHelpAttachmentResponse(&ticket.Attachments[i]))
	}
	return &helpdto.AdminGetHelpTicketResponse{
		Description: ticket.Description,
		Files:       files,
		Attachments: files,
	}, nil
}

func (s *HelpSupportService) AdminUpdateTicketStatus(ctx context.Context, tid, status string) (*helpdto.UpdateHelpTicketStatusResponse, error) {
	serial, err := parseTicketSerial(tid)
	if err != nil {
		return nil, err
	}
	var nextStatus models.HelpTicketStatus
	switch status {
	case helpdto.HelpTicketStatusResolved:
		nextStatus = models.HelpTicketStatusResolved
	case helpdto.HelpTicketStatusPending:
		nextStatus = models.HelpTicketStatusPending
	case helpdto.HelpTicketStatusClosed:
		nextStatus = models.HelpTicketStatusClosed
	default:
		return nil, apperrors.ErrHelpInvalidStatus
	}
	ticket, err := s.repo.UpdateTicketStatus(ctx, serial, nextStatus)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrHelpTicketNotFound
		}
		return nil, err
	}
	return &helpdto.UpdateHelpTicketStatusResponse{
		Message: "Ticket status updated successfully",
		SrNo:    ticket.SerialNo,
		Status:  string(ticket.Status),
	}, nil
}

func (s *HelpSupportService) AdminListFeedback(ctx context.Context, page, limit int) (*helpdto.AdminListHelpFeedbackResponse, error) {
	page, limit, offset := helpPagination(page, limit, AdminHelpFeedbackPerPage, AdminHelpFeedbackPerPage)
	rows, total, err := s.repo.ListFeedback(ctx, limit, offset)
	if err != nil {
		return nil, err
	}
	items := make([]helpdto.AdminHelpFeedbackItem, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		fullName := strings.TrimSpace(row.User.FirstName + " " + row.User.LastName)
		if fullName == "" {
			fullName = row.User.Email
		}
		items = append(items, helpdto.AdminHelpFeedbackItem{
			ID: row.ID.String(),
			User: helpdto.HelpFeedbackUser{
				ID:        row.User.ID.String(),
				FirstName: row.User.FirstName,
				LastName:  row.User.LastName,
				Name:      fullName,
				Email:     row.User.Email,
			},
			Stars:     row.Stars,
			Feedback:  row.Feedback,
			CreatedAt: row.CreatedAt,
		})
	}
	totalPages := int((total + int64(limit) - 1) / int64(limit))
	return &helpdto.AdminListHelpFeedbackResponse{
		Feedback:   items,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
		HasMore:    int64(page*limit) < total,
	}, nil
}
