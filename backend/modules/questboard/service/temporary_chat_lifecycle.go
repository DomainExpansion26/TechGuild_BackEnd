package service

import (
	"context"
	"log"
	"time"

	"techguild-backend/database/postgres"

	"github.com/google/uuid"
	chatsvc "techguild-chat/services"
)

func closeTemporaryChatsForApplication(applicationID uuid.UUID) {
	if postgres.DB == nil {
		log.Printf("[TemporaryChatLifecycle] database not initialized; skipping close for application %s", applicationID)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := chatsvc.NewChannelService(postgres.DB, nil).CloseTemporaryChatsForApplication(ctx, applicationID, nil); err != nil {
		log.Printf("[TemporaryChatLifecycle] failed to close temporary chats for application %s: %v", applicationID, err)
	}
}

func closeTemporaryChatsForQuest(questID uuid.UUID) {
	if postgres.DB == nil {
		log.Printf("[TemporaryChatLifecycle] database not initialized; skipping close for quest %s", questID)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := chatsvc.NewChannelService(postgres.DB, nil).CloseTemporaryChatsForQuest(ctx, questID, nil); err != nil {
		log.Printf("[TemporaryChatLifecycle] failed to close temporary chats for quest %s: %v", questID, err)
	}
}
