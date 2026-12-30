package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"techguild-chat/dto"
	"techguild-chat/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrTemporaryChatNotFound    = errors.New("temporary chat not found")
	ErrTemporaryChatForbidden   = errors.New("only the quest client can manage this temporary chat")
	ErrTemporaryChatNotEligible = errors.New("application is not eligible for temporary chat")
	ErrTemporaryChatEnded       = errors.New("temporary chat has already ended")
)

type TemporaryChannelService interface {
	StartTemporaryChat(ctx context.Context, clientID uuid.UUID, applicationID uuid.UUID) (*dto.ChannelDetailResponse, error)
	EndTemporaryChat(ctx context.Context, clientID uuid.UUID, channelID string) (*dto.EndTemporaryChatResponse, error)
}

type TemporaryChatCloser interface {
	CloseTemporaryChatsForApplication(ctx context.Context, applicationID uuid.UUID, endedBy *uuid.UUID) error
	CloseTemporaryChatsForQuest(ctx context.Context, questID uuid.UUID, endedBy *uuid.UUID) error
}

func temporaryChatChannelID(applicationID uuid.UUID) string {
	return "temp-" + applicationID.String()
}

func temporaryApplicationActive(status string) bool {
	return status == "pending" || status == "shortlisted"
}

func temporaryQuestActive(status string) bool {
	return status == "open" || status == "published"
}

// StartTemporaryChat creates (or returns) the client-owned pre-hire chat for an application.
func (s *channelService) StartTemporaryChat(ctx context.Context, clientID uuid.UUID, applicationID uuid.UUID) (*dto.ChannelDetailResponse, error) {
	type applicationRow struct {
		ID            uuid.UUID
		QuestID       uuid.UUID
		FreelancerID  uuid.UUID
		PartyID       *uuid.UUID
		Status        string
		QuestClientID uuid.UUID
		QuestTitle    string
		QuestStatus   string
	}
	var row applicationRow
	err := s.db.WithContext(ctx).
		Table("quest_applications qa").
		Select("qa.id, qa.quest_id, qa.freelancer_id, qa.party_id, qa.status, q.client_id AS quest_client_id, q.title AS quest_title, q.status AS quest_status").
		Joins("JOIN quests q ON q.id = qa.quest_id").
		Where("qa.id = ?", applicationID).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTemporaryChatNotFound
		}
		return nil, fmt.Errorf("failed to load application: %w", err)
	}
	if row.QuestClientID != clientID {
		return nil, ErrTemporaryChatForbidden
	}
	if !temporaryApplicationActive(row.Status) || !temporaryQuestActive(row.QuestStatus) {
		return nil, ErrTemporaryChatNotEligible
	}

	channelID := temporaryChatChannelID(applicationID)
	var existing models.ChatChannel
	err = s.db.WithContext(ctx).Where("id = ?", channelID).First(&existing).Error
	if err == nil {
		if existing.EndedAt != nil {
			return nil, ErrTemporaryChatEnded
		}
		return toChannelDetail(&existing), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing temporary chat: %w", err)
	}

	now := time.Now().UTC()
	channel := models.ChatChannel{
		ID:            channelID,
		Type:          models.ChannelTypeTemporary,
		Name:          "Temporary: " + row.QuestTitle,
		QuestID:       &row.QuestID,
		ApplicationID: &row.ID,
		CreatedBy:     &clientID,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	members := []models.ChannelMember{
		{ID: uuid.New(), ChannelID: channelID, UserID: clientID, Role: models.MemberRoleClient, JoinedAt: now},
		{ID: uuid.New(), ChannelID: channelID, UserID: row.FreelancerID, Role: models.MemberRoleMember, JoinedAt: now},
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&channel).Error; err != nil {
			return err
		}
		return tx.Create(&members).Error
	})
	if err != nil {
		// A concurrent start may have won the unique application/channel id.
		var raced models.ChatChannel
		if lookupErr := s.db.WithContext(ctx).Where("id = ?", channelID).First(&raced).Error; lookupErr == nil {
			if raced.EndedAt != nil {
				return nil, ErrTemporaryChatEnded
			}
			return toChannelDetail(&raced), nil
		}
		return nil, fmt.Errorf("failed to create temporary chat: %w", err)
	}

	return toChannelDetail(&channel), nil
}

// EndTemporaryChat makes the chat read-only; only the quest client may call it.
func (s *channelService) EndTemporaryChat(ctx context.Context, clientID uuid.UUID, channelID string) (*dto.EndTemporaryChatResponse, error) {
	var channel models.ChatChannel
	if err := s.db.WithContext(ctx).Where("id = ? AND type = ?", channelID, models.ChannelTypeTemporary).First(&channel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTemporaryChatNotFound
		}
		return nil, fmt.Errorf("failed to load temporary chat: %w", err)
	}
	if channel.QuestID == nil {
		return nil, ErrTemporaryChatNotFound
	}
	var questOwner struct{ ClientID uuid.UUID }
	if err := s.db.WithContext(ctx).Table("quests").Select("client_id").Where("id = ?", *channel.QuestID).Take(&questOwner).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTemporaryChatNotFound
		}
		return nil, fmt.Errorf("failed to load quest owner: %w", err)
	}
	if questOwner.ClientID != clientID {
		return nil, ErrTemporaryChatForbidden
	}
	if channel.EndedAt != nil {
		return &dto.EndTemporaryChatResponse{
			ChannelID: channel.ID,
			EndedAt:   channel.EndedAt.UTC(),
			Message:   "Temporary chat already ended",
		}, nil
	}

	now := time.Now().UTC()
	res := s.db.WithContext(ctx).Model(&models.ChatChannel{}).
		Where("id = ? AND ended_at IS NULL", channelID).
		Updates(map[string]interface{}{"ended_at": now, "ended_by": clientID, "updated_at": now})
	if res.Error != nil {
		return nil, fmt.Errorf("failed to end temporary chat: %w", res.Error)
	}

	var ended models.ChatChannel
	if err := s.db.WithContext(ctx).Where("id = ?", channelID).First(&ended).Error; err != nil {
		return nil, fmt.Errorf("failed to reload temporary chat: %w", err)
	}
	endedAt := now
	if ended.EndedAt != nil {
		endedAt = ended.EndedAt.UTC()
	}
	if res.RowsAffected > 0 {
		publishChannelEvent(ctx, s.centrifugoService, models.ChannelTypeTemporary, channelID, map[string]interface{}{
			"event":      "channel.ended",
			"channel_id": channelID,
			"ended_at":   endedAt,
			"ended_by":   clientID.String(),
		})
	}
	return &dto.EndTemporaryChatResponse{
		ChannelID: channelID,
		EndedAt:   endedAt,
		Message:   "Temporary chat ended",
	}, nil
}

func (s *channelService) CloseTemporaryChatsForApplication(ctx context.Context, applicationID uuid.UUID, endedBy *uuid.UUID) error {
	return s.closeTemporaryChats(ctx, "application_id = ?", applicationID, endedBy)
}

func (s *channelService) CloseTemporaryChatsForQuest(ctx context.Context, questID uuid.UUID, endedBy *uuid.UUID) error {
	return s.closeTemporaryChats(ctx, "quest_id = ?", questID, endedBy)
}

func (s *channelService) closeTemporaryChats(ctx context.Context, filter string, value interface{}, endedBy *uuid.UUID) error {
	var ids []string
	if err := s.db.WithContext(ctx).Model(&models.ChatChannel{}).
		Where("type = ? AND ended_at IS NULL", models.ChannelTypeTemporary).
		Where(filter, value).
		Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("failed to find active temporary chats: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}

	now := time.Now().UTC()
	updates := map[string]interface{}{"ended_at": now, "updated_at": now}
	if endedBy != nil {
		updates["ended_by"] = *endedBy
	}
	if err := s.db.WithContext(ctx).Model(&models.ChatChannel{}).
		Where("id IN ? AND ended_at IS NULL", ids).
		Updates(updates).Error; err != nil {
		return fmt.Errorf("failed to close temporary chats: %w", err)
	}

	for _, id := range ids {
		event := map[string]interface{}{
			"event":      "channel.ended",
			"channel_id": id,
			"ended_at":   now,
		}
		if endedBy != nil {
			event["ended_by"] = endedBy.String()
		}
		publishChannelEvent(ctx, s.centrifugoService, models.ChannelTypeTemporary, id, event)
	}
	return nil
}
