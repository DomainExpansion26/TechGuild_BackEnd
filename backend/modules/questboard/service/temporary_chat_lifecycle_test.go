package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"techguild-backend/database/postgres"
	chatmodels "techguild-chat/models"
)

func setupTemporaryChatLifecycleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&chatmodels.ChatChannel{}, &chatmodels.ChannelMember{}); err != nil {
		t.Fatalf("auto-migrate chat schema: %v", err)
	}
	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
	return db
}

func seedTempChatLifecycleChannel(t *testing.T, db *gorm.DB, questID, appID uuid.UUID) string {
	t.Helper()
	id := "temp-" + appID.String()
	clientID, freelancerID := uuid.New(), uuid.New()
	ch := chatmodels.ChatChannel{
		ID:            id,
		Type:          chatmodels.ChannelTypeTemporary,
		Name:          "Temporary: lifecycle",
		QuestID:       &questID,
		ApplicationID: &appID,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatalf("seed temp channel: %v", err)
	}
	now := ch.CreatedAt
	members := []chatmodels.ChannelMember{
		{ID: uuid.New(), ChannelID: id, UserID: clientID, Role: chatmodels.MemberRoleClient, JoinedAt: now},
		{ID: uuid.New(), ChannelID: id, UserID: freelancerID, Role: chatmodels.MemberRoleMember, JoinedAt: now},
	}
	if err := db.Create(&members).Error; err != nil {
		t.Fatalf("seed temp members: %v", err)
	}
	return id
}

func tempChatChannelEndedCount(t *testing.T, db *gorm.DB, channelID string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&chatmodels.ChatChannel{}).
		Where("id = ? AND ended_at IS NOT NULL", channelID).
		Count(&count).Error; err != nil {
		t.Fatalf("count ended channel: %v", err)
	}
	return count
}

func TestCloseTemporaryChatsHelper(t *testing.T) {
	db := setupTemporaryChatLifecycleTestDB(t)
	questID, otherQuestID := uuid.New(), uuid.New()
	questAppID, closedByAppID, untouchedAppID := uuid.New(), uuid.New(), uuid.New()

	questChannelID := seedTempChatLifecycleChannel(t, db, questID, questAppID)
	appChannelID := seedTempChatLifecycleChannel(t, db, otherQuestID, closedByAppID)
	untouchedChannelID := seedTempChatLifecycleChannel(t, db, otherQuestID, untouchedAppID)

	closeTemporaryChatsForQuest(questID)
	if got := tempChatChannelEndedCount(t, db, questChannelID); got != 1 {
		t.Fatalf("expected quest temp chat closed, count=%d", got)
	}
	if got := tempChatChannelEndedCount(t, db, appChannelID); got != 0 {
		t.Fatalf("unrelated quest temp chat must stay active, count=%d", got)
	}

	closeTemporaryChatsForApplication(closedByAppID)
	if got := tempChatChannelEndedCount(t, db, appChannelID); got != 1 {
		t.Fatalf("expected application temp chat closed, count=%d", got)
	}
	if got := tempChatChannelEndedCount(t, db, untouchedChannelID); got != 0 {
		t.Fatalf("unrelated application temp chat must stay active, count=%d", got)
	}

	// Missing rows are a no-op and must not panic.
	closeTemporaryChatsForQuest(uuid.New())
	closeTemporaryChatsForApplication(uuid.New())
}
