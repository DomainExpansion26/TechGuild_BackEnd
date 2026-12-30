package services

import (
	"context"
	"errors"
	"fmt"
	"log"

	"techguild-chat/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrChannelClosed = errors.New("channel is closed and read-only")

// requireChannelAccess returns ErrChannelNotFound for missing channels and ErrNotChannelMember for non-members.
func requireChannelAccess(ctx context.Context, db *gorm.DB, channelID string, userID uuid.UUID) (*models.ChatChannel, *models.ChannelMember, error) {
	var channel models.ChatChannel
	if err := db.WithContext(ctx).Where("id = ?", channelID).First(&channel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrChannelNotFound
		}
		return nil, nil, fmt.Errorf("failed to fetch channel: %w", err)
	}

	var member models.ChannelMember
	if err := db.WithContext(ctx).
		Where("channel_id = ? AND user_id = ?", channelID, userID).
		First(&member).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotChannelMember
		}
		return nil, nil, fmt.Errorf("failed to verify channel membership: %w", err)
	}

	return &channel, &member, nil
}

// requireWritableChannel rejects ended channels and temporary chats whose application/quest is no longer eligible.
func requireWritableChannel(ctx context.Context, db *gorm.DB, channelID string, userID uuid.UUID) (*models.ChatChannel, *models.ChannelMember, error) {
	channel, member, err := requireChannelAccess(ctx, db, channelID, userID)
	if err != nil {
		return nil, nil, err
	}
	if channel.EndedAt != nil {
		return nil, nil, ErrChannelClosed
	}
	if channel.Type == models.ChannelTypeTemporary {
		if channel.ApplicationID == nil || channel.QuestID == nil {
			return nil, nil, ErrChannelClosed
		}
		var state struct {
			ApplicationStatus string
			QuestStatus       string
		}
		err := db.WithContext(ctx).
			Table("quest_applications qa").
			Select("qa.status AS application_status, q.status AS quest_status").
			Joins("JOIN quests q ON q.id = qa.quest_id").
			Where("qa.id = ?", *channel.ApplicationID).
			Take(&state).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, ErrChannelClosed
			}
			return nil, nil, fmt.Errorf("failed to verify temporary chat eligibility: %w", err)
		}
		if !temporaryApplicationActive(state.ApplicationStatus) || !temporaryQuestActive(state.QuestStatus) {
			return nil, nil, ErrChannelClosed
		}
	}
	return channel, member, nil
}

func ensureChannelExists(ctx context.Context, db *gorm.DB, channelID string) error {
	var channel models.ChatChannel
	if err := db.WithContext(ctx).Select("id").Where("id = ?", channelID).First(&channel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrChannelNotFound
		}
		return fmt.Errorf("failed to fetch channel: %w", err)
	}
	return nil
}

func publishChannelEvent(ctx context.Context, centrifugo CentrifugoService, channelType models.ChannelType, channelID string, event interface{}) {
	if centrifugo == nil {
		return
	}
	if err := centrifugo.Publish(ctx, channelID, event); err != nil {
		log.Printf("[ChatSystem] failed to publish event to channel %s: %v", channelID, err)
	}
	if channelType != "" {
		namespaced := fmt.Sprintf("%s:%s", channelType, channelID)
		if err := centrifugo.Publish(ctx, namespaced, event); err != nil {
			log.Printf("[ChatSystem] failed to publish event to channel %s: %v", namespaced, err)
		}
	}
}
