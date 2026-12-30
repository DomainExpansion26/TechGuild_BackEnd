package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"techguild-chat/config"
	"techguild-chat/dto"
	"techguild-chat/models"
	"techguild-chat/utils"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type FileService interface {
	UploadFileContent(ctx context.Context, userID uuid.UUID, channelID string, filename string, content []byte, size int64, contentType string) (*dto.UploadFileResponse, error)
	MaxFileSizeBytes() int64
}

type fileService struct {
	cfg          *config.Config
	db           *gorm.DB
	centrifugo   CentrifugoService
	virusScanner utils.VirusScanHook
}

func NewFileService(cfg *config.Config, db *gorm.DB, centrifugo CentrifugoService) FileService {
	return &fileService{
		cfg:          cfg,
		db:           db,
		centrifugo:   centrifugo,
		virusScanner: newVirusScanner(cfg),
	}
}

func newVirusScanner(cfg *config.Config) utils.VirusScanHook {
	if strings.TrimSpace(cfg.ClamAVAddr) != "" {
		return utils.NewClamAVScanner(cfg.ClamAVAddr, 15*time.Second)
	}
	if isDevelopmentAppEnv(cfg.AppEnv) {
		log.Println("[FileService] CLAMAV_ADDR not set; using development-only virus scanner")
		return &utils.DevelopmentVirusScanner{}
	}
	return &utils.UnavailableVirusScanner{Reason: "CLAMAV_ADDR is not configured"}
}

func (s *fileService) MaxFileSizeBytes() int64 {
	if s.cfg == nil || s.cfg.MaxFileSizeBytes <= 0 {
		return 25 * 1024 * 1024
	}
	return s.cfg.MaxFileSizeBytes
}

func isDevelopmentAppEnv(appEnv string) bool {
	if strings.TrimSpace(appEnv) == "" {
		return false
	}
	return config.IsDevelopmentEnv(appEnv, os.Getenv("GIN_MODE"))
}

// UploadFileContent handles file content upload, validates extension/size, scans, stores, and broadcasts
func (s *fileService) UploadFileContent(ctx context.Context, userID uuid.UUID, channelID string, filename string, content []byte, size int64, contentType string) (*dto.UploadFileResponse, error) {
	if len(content) == 0 {
		return nil, utils.ErrEmptyFile
	}

	// 1. Scoped to channel members only
	channel, _, err := requireWritableChannel(ctx, s.db, channelID, userID)
	if err != nil {
		return nil, err
	}

	// 2. Validate actual file content size and sniff MIME type against extension
	sniffedType, err := utils.ValidateFileContent(filename, content, s.cfg.MaxFileSizeBytes)
	if err != nil {
		return nil, err
	}
	size = int64(len(content))
	contentType = sniffedType

	// 3. Virus scanning hook (flagged open item in PDF)
	isClean, threatDetails, err := s.virusScanner.ScanFile(filename, content)
	if err != nil || !isClean {
		log.Printf("[FileService] Virus scan rejected file %s: %s", filename, threatDetails)
		return nil, fmt.Errorf("file rejected by virus scan: %s", threatDetails)
	}

	// 4. Store file in R2 (local disk is development-only fallback)
	fileExt := strings.ToLower(filepath.Ext(filename))
	fileURL, err := s.persistFile(ctx, channelID, fileExt, content, contentType)
	if err != nil {
		return nil, fmt.Errorf("failed to persist file: %w", err)
	}

	// 5. Record message in communication_records
	return s.createFileShareRecord(ctx, userID, channel, filename, fileURL, size, contentType)
}

func (s *fileService) createFileShareRecord(ctx context.Context, userID uuid.UUID, channel *models.ChatChannel, fileName, fileURL string, fileSize int64, contentType string) (*dto.UploadFileResponse, error) {
	now := time.Now().UTC()
	metaBytes, err := json.Marshal(map[string]interface{}{
		"file_name":    fileName,
		"file_size":    fileSize,
		"content_type": contentType,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to encode file metadata: %w", err)
	}
	metaJSON := datatypes.JSON(metaBytes)

	record := models.CommunicationRecord{
		ID:          uuid.New(),
		QuestID:     channel.QuestID,
		PartyID:     channel.PartyID,
		FromUserID:  userID,
		ChannelID:   channel.ID,
		ChannelType: channel.Type,
		ContentRef:  &fileURL,
		ContentText: fileName,
		MessageType: models.MessageTypeFileShare,
		Metadata:    metaJSON,
		IsPinned:    false,
		Deleted:     false,
		CreatedAt:   now,
	}

	if err := s.db.WithContext(ctx).Create(&record).Error; err != nil {
		return nil, fmt.Errorf("failed to persist file record: %w", err)
	}

	senderName := s.getUserFullName(ctx, userID)

	msgResp := dto.MessageResponse{
		ID:          record.ID,
		ChannelID:   record.ChannelID,
		ChannelType: string(record.ChannelType),
		FromUserID:  record.FromUserID,
		SenderName:  senderName,
		ContentRef:  record.ContentRef,
		ContentText: record.ContentText,
		MessageType: string(record.MessageType),
		CreatedAt:   record.CreatedAt,
		Metadata: map[string]interface{}{
			"file_name":    fileName,
			"file_size":    fileSize,
			"content_type": contentType,
		},
	}

	// Real-time Centrifugo delivery
	event := map[string]interface{}{
		"event":   "message.created",
		"message": msgResp,
	}
	publishChannelEvent(ctx, s.centrifugo, channel.Type, channel.ID, event)

	return &dto.UploadFileResponse{
		MessageID:   record.ID.String(),
		FileName:    fileName,
		FileURL:     fileURL,
		FileSize:    fileSize,
		ContentType: contentType,
		Message:     msgResp,
	}, nil
}

func (s *fileService) persistFile(ctx context.Context, channelID, fileExt string, content []byte, contentType string) (string, error) {
	objectKey := fmt.Sprintf("chats/%s/%s%s", channelID, uuid.New().String(), fileExt)

	if s.r2Configured() {
		if err := s.putR2Object(ctx, objectKey, content, contentType); err != nil {
			return "", err
		}
		if strings.TrimSpace(s.cfg.R2PublicURL) == "" {
			return "", fmt.Errorf("R2_PUBLIC_URL is not configured")
		}
		return fmt.Sprintf("%s/%s", strings.TrimSuffix(s.cfg.R2PublicURL, "/"), objectKey), nil
	}
	if s.r2PartiallyConfigured() {
		return "", fmt.Errorf("incomplete R2 credentials configuration")
	}
	// Development fallback when R2 credentials are unset; production requires R2.
	if !isDevelopmentAppEnv(s.cfg.AppEnv) {
		return "", fmt.Errorf("R2 storage credentials are not configured")
	}

	uploadsDir := "./uploads/chat"
	if err := os.MkdirAll(uploadsDir, 0755); err != nil {
		return "", fmt.Errorf("create uploads directory: %w", err)
	}

	uniqueFileName := filepath.Base(objectKey)
	filePath := filepath.Join(uploadsDir, uniqueFileName)
	if err := os.WriteFile(filePath, content, 0644); err != nil {
		return "", fmt.Errorf("write file: %w", err)
	}

	return fmt.Sprintf("/uploads/chat/%s", uniqueFileName), nil
}

func (s *fileService) getUserFullName(ctx context.Context, userID uuid.UUID) string {
	type userSimple struct {
		FirstName string
		LastName  string
	}
	var u userSimple
	if err := s.db.WithContext(ctx).Table("users").Select("first_name, last_name").Where("id = ?", userID).Scan(&u).Error; err != nil {
		log.Printf("[FileService] failed to fetch sender name: %v", err)
	}
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}
