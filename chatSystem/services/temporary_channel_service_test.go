package services

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"techguild-chat/dto"
	"techguild-chat/models"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type tempTestQuest struct {
	ID       uuid.UUID `gorm:"type:uuid;primaryKey"`
	ClientID uuid.UUID `gorm:"type:uuid;not null"`
	Title    string
	Status   string
}

func (tempTestQuest) TableName() string { return "quests" }

type tempTestApplication struct {
	ID           uuid.UUID  `gorm:"type:uuid;primaryKey"`
	QuestID      uuid.UUID  `gorm:"type:uuid;not null"`
	FreelancerID uuid.UUID  `gorm:"type:uuid;not null"`
	PartyID      *uuid.UUID `gorm:"type:uuid"`
	Status       string
}

func (tempTestApplication) TableName() string { return "quest_applications" }

func newTempChatTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&tempTestQuest{}, &tempTestApplication{}); err != nil {
		t.Fatalf("migrate quest fixtures: %v", err)
	}
	// SQLite's driver only scans time.Time from columns declared datetime/timestamp,
	// not GORM's postgres "timestamptz" type, so mirror the chat tables explicitly.
	schema := []string{
		`CREATE TABLE chat_channels (
			id varchar(100) PRIMARY KEY,
			type varchar(50) NOT NULL,
			name varchar(255) NOT NULL,
			quest_id text,
			party_id text,
			application_id text UNIQUE,
			created_by text,
			dm_key varchar(100) UNIQUE,
			ended_at datetime,
			ended_by text,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL
		)`,
		`CREATE TABLE channel_members (
			id text PRIMARY KEY,
			channel_id varchar(100) NOT NULL,
			user_id text NOT NULL,
			role varchar(50) NOT NULL DEFAULT 'member',
			muted boolean NOT NULL DEFAULT 0,
			joined_at datetime NOT NULL,
			UNIQUE(channel_id, user_id)
		)`,
		`CREATE TABLE communication_records (
			id text PRIMARY KEY,
			quest_id text,
			party_id text,
			from_user_id text NOT NULL,
			to_user_id text,
			channel_id varchar(100) NOT NULL,
			channel_type varchar(50) NOT NULL,
			reply_to_id text,
			content_ref text,
			content_text text NOT NULL,
			message_type varchar(50) NOT NULL DEFAULT 'text',
			metadata text,
			is_pinned boolean NOT NULL DEFAULT 0,
			deleted boolean NOT NULL DEFAULT 0,
			created_at datetime NOT NULL,
			edited_at datetime
		)`,
		`CREATE TABLE message_reactions (
			id text PRIMARY KEY,
			message_id text NOT NULL,
			user_id text NOT NULL,
			emoji varchar(64) NOT NULL,
			created_at datetime NOT NULL,
			UNIQUE(message_id, user_id, emoji)
		)`,
	}
	for _, stmt := range schema {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create chat schema: %v", err)
		}
	}
	return db
}

func seedTempChatFixture(t *testing.T, db *gorm.DB, appStatus, questStatus string) (uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	clientID, freelancerID := uuid.New(), uuid.New()
	questID, appID := uuid.New(), uuid.New()
	quest := tempTestQuest{ID: questID, ClientID: clientID, Title: "Website Redesign", Status: questStatus}
	if err := db.Create(&quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	app := tempTestApplication{ID: appID, QuestID: questID, FreelancerID: freelancerID, Status: appStatus}
	if err := db.Create(&app).Error; err != nil {
		t.Fatalf("seed application: %v", err)
	}
	return questID, appID, clientID, freelancerID
}

func TestStartTemporaryChat_Individual(t *testing.T) {
	db := newTempChatTestDB(t)
	questID, appID, clientID, freelancerID := seedTempChatFixture(t, db, "pending", "open")
	svc := NewChannelService(db, nil)

	res, err := svc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if res.ID != "temp-"+appID.String() || res.Type != string(models.ChannelTypeTemporary) {
		t.Fatalf("unexpected channel: %+v", res)
	}
	var channel models.ChatChannel
	if err := db.First(&channel, "id = ?", res.ID).Error; err != nil {
		t.Fatalf("load channel: %v", err)
	}
	if channel.QuestID == nil || *channel.QuestID != questID {
		t.Fatalf("expected quest linked, got %v", channel.QuestID)
	}
	if channel.PartyID != nil {
		t.Fatalf("expected nil party_id, got %v", channel.PartyID)
	}
	var members []models.ChannelMember
	if err := db.Where("channel_id = ?", res.ID).Find(&members).Error; err != nil {
		t.Fatalf("load members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("expected 2 members, got %d", len(members))
	}
	seen := map[uuid.UUID]bool{}
	for _, m := range members {
		seen[m.UserID] = true
	}
	if !seen[clientID] || !seen[freelancerID] {
		t.Fatalf("expected client+freelancer, got %v", seen)
	}
}

func TestStartTemporaryChat_PartyOnlyLeader(t *testing.T) {
	db := newTempChatTestDB(t)
	questID, appID, clientID, leaderID := seedTempChatFixture(t, db, "pending", "open")
	partyID, extraMemberID := uuid.New(), uuid.New()
	if err := db.Model(&tempTestApplication{}).Where("id = ?", appID).Update("party_id", partyID).Error; err != nil {
		t.Fatalf("set party: %v", err)
	}
	svc := NewChannelService(db, nil)
	if _, err := svc.StartTemporaryChat(context.Background(), clientID, appID); err != nil {
		t.Fatalf("start party chat: %v", err)
	}
	var members []models.ChannelMember
	if err := db.Where("channel_id = ?", "temp-"+appID.String()).Find(&members).Error; err != nil {
		t.Fatalf("load members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("expected 2 members, got %d", len(members))
	}
	for _, m := range members {
		if m.UserID == extraMemberID {
			t.Fatal("non-leader party member must not be added")
		}
	}
	_ = questID
	_ = leaderID
}

func TestStartTemporaryChat_RejectsNonClient(t *testing.T) {
	db := newTempChatTestDB(t)
	_, appID, _, freelancerID := seedTempChatFixture(t, db, "pending", "open")
	svc := NewChannelService(db, nil)
	_, err := svc.StartTemporaryChat(context.Background(), freelancerID, appID)
	if !errors.Is(err, ErrTemporaryChatForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	var count int64
	db.Model(&models.ChatChannel{}).Count(&count)
	if count != 0 {
		t.Fatalf("non-client must not create channel, count=%d", count)
	}
}

func TestStartTemporaryChat_RejectsIneligible(t *testing.T) {
	cases := []struct {
		name, appStatus, questStatus string
		wantErr                      bool
	}{
		{"pending-open", "pending", "open", false},
		{"shortlisted-published", "shortlisted", "published", false},
		{"rejected", "rejected", "open", true},
		{"withdrawn", "withdrawn", "open", true},
		{"accepted", "accepted", "open", true},
		{"quest-in-progress", "pending", "in_progress", true},
		{"quest-cancelled", "pending", "cancelled", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTempChatTestDB(t)
			_, appID, clientID, _ := seedTempChatFixture(t, db, tc.appStatus, tc.questStatus)
			svc := NewChannelService(db, nil)
			_, err := svc.StartTemporaryChat(context.Background(), clientID, appID)
			if tc.wantErr && !errors.Is(err, ErrTemporaryChatNotEligible) {
				t.Fatalf("expected not eligible, got %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestStartTemporaryChat_IdempotentAndNoRestart(t *testing.T) {
	db := newTempChatTestDB(t)
	_, appID, clientID, _ := seedTempChatFixture(t, db, "pending", "open")
	svc := NewChannelService(db, nil)
	first, err := svc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	second, err := svc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil || second.ID != first.ID {
		t.Fatalf("expected same channel, got %+v %v", second, err)
	}
	ended := time.Now().UTC()
	if err := db.Model(&models.ChatChannel{}).Where("id = ?", first.ID).Update("ended_at", ended).Error; err != nil {
		t.Fatalf("end channel: %v", err)
	}
	if _, err := svc.StartTemporaryChat(context.Background(), clientID, appID); !errors.Is(err, ErrTemporaryChatEnded) {
		t.Fatalf("expected ended, got %v", err)
	}
}

func TestEndTemporaryChat_ClientOnly(t *testing.T) {
	db := newTempChatTestDB(t)
	_, appID, clientID, freelancerID := seedTempChatFixture(t, db, "pending", "open")
	svc := NewChannelService(db, nil)
	started, err := svc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := svc.EndTemporaryChat(context.Background(), freelancerID, started.ID); !errors.Is(err, ErrTemporaryChatForbidden) {
		t.Fatalf("expected forbidden for freelancer, got %v", err)
	}
	if _, err := svc.EndTemporaryChat(context.Background(), clientID, "temp-"+uuid.NewString()); !errors.Is(err, ErrTemporaryChatNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	dm := models.ChatChannel{ID: "dm-1", Type: models.ChannelTypeDM, Name: "dm"}
	if err := db.Create(&dm).Error; err != nil {
		t.Fatalf("create dm: %v", err)
	}
	if _, err := svc.EndTemporaryChat(context.Background(), clientID, dm.ID); !errors.Is(err, ErrTemporaryChatNotFound) {
		t.Fatalf("expected not found for non-temp, got %v", err)
	}
}

func TestEndTemporaryChat_Idempotent(t *testing.T) {
	db := newTempChatTestDB(t)
	_, appID, clientID, _ := seedTempChatFixture(t, db, "pending", "open")
	svc := NewChannelService(db, nil)
	started, err := svc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	first, err := svc.EndTemporaryChat(context.Background(), clientID, started.ID)
	if err != nil {
		t.Fatalf("end: %v", err)
	}
	var channel models.ChatChannel
	if err := db.First(&channel, "id = ?", started.ID).Error; err != nil {
		t.Fatalf("load channel: %v", err)
	}
	if channel.EndedAt == nil || channel.EndedBy == nil || *channel.EndedBy != clientID {
		t.Fatalf("expected ended fields set, got ended_at=%v ended_by=%v", channel.EndedAt, channel.EndedBy)
	}
	second, err := svc.EndTemporaryChat(context.Background(), clientID, started.ID)
	if err != nil {
		t.Fatalf("second end: %v", err)
	}
	if !second.EndedAt.Equal(first.EndedAt) {
		t.Fatalf("expected idempotent ended_at, got %v vs %v", second.EndedAt, first.EndedAt)
	}
}

func TestCloseTemporaryChatsForApplication(t *testing.T) {
	db := newTempChatTestDB(t)
	app1, app2 := uuid.New(), uuid.New()
	ch1 := models.ChatChannel{ID: "temp-1", Type: models.ChannelTypeTemporary, Name: "t1", ApplicationID: &app1}
	ch2 := models.ChatChannel{ID: "temp-2", Type: models.ChannelTypeTemporary, Name: "t2", ApplicationID: &app2}
	if err := db.Create(&ch1).Error; err != nil {
		t.Fatalf("seed ch1: %v", err)
	}
	if err := db.Create(&ch2).Error; err != nil {
		t.Fatalf("seed ch2: %v", err)
	}
	svc := NewChannelService(db, nil)
	if err := svc.CloseTemporaryChatsForApplication(context.Background(), app1, nil); err != nil {
		t.Fatalf("close app: %v", err)
	}
	var got1, got2 models.ChatChannel
	db.First(&got1, "id = ?", "temp-1")
	db.First(&got2, "id = ?", "temp-2")
	if got1.EndedAt == nil {
		t.Fatal("expected matching chat closed")
	}
	if got2.EndedAt != nil {
		t.Fatal("other chat must stay active")
	}
}

func TestCloseTemporaryChatsForQuest(t *testing.T) {
	db := newTempChatTestDB(t)
	questID, otherQuestID := uuid.New(), uuid.New()
	endedAt := time.Now().UTC().Add(-time.Hour)
	ch1 := models.ChatChannel{ID: "temp-q1", Type: models.ChannelTypeTemporary, Name: "t1", QuestID: &questID}
	ch2 := models.ChatChannel{ID: "temp-q2", Type: models.ChannelTypeTemporary, Name: "t2", QuestID: &questID}
	ch3 := models.ChatChannel{ID: "temp-q3", Type: models.ChannelTypeTemporary, Name: "t3", QuestID: &otherQuestID}
	ch4 := models.ChatChannel{ID: "temp-q4", Type: models.ChannelTypeTemporary, Name: "t4", QuestID: &questID, EndedAt: &endedAt}
	for _, ch := range []*models.ChatChannel{&ch1, &ch2, &ch3, &ch4} {
		if err := db.Create(ch).Error; err != nil {
			t.Fatalf("seed %s: %v", ch.ID, err)
		}
	}
	svc := NewChannelService(db, nil)
	if err := svc.CloseTemporaryChatsForQuest(context.Background(), questID, nil); err != nil {
		t.Fatalf("close quest: %v", err)
	}
	var got1, got2, got3, got4 models.ChatChannel
	db.First(&got1, "id = ?", "temp-q1")
	db.First(&got2, "id = ?", "temp-q2")
	db.First(&got3, "id = ?", "temp-q3")
	db.First(&got4, "id = ?", "temp-q4")
	if got1.EndedAt == nil || got2.EndedAt == nil {
		t.Fatal("expected active quest chats closed")
	}
	if got3.EndedAt != nil {
		t.Fatal("other quest chat must stay active")
	}
	if got4.EndedAt == nil || !got4.EndedAt.Equal(endedAt) {
		t.Fatalf("pre-ended timestamp must be preserved, got %v", got4.EndedAt)
	}
}

func TestTemporaryChatReadOnlyAfterEnd(t *testing.T) {
	db := newTempChatTestDB(t)
	_, appID, clientID, freelancerID := seedTempChatFixture(t, db, "pending", "open")
	channelSvc := NewChannelService(db, nil)
	msgSvc := NewMessageService(db, nil)
	started, err := channelSvc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	msg, err := msgSvc.SendMessage(context.Background(), clientID, started.ID, dto.SendMessageRequest{ContentText: "hello"})
	if err != nil {
		t.Fatalf("send before end: %v", err)
	}
	if _, err := channelSvc.EndTemporaryChat(context.Background(), clientID, started.ID); err != nil {
		t.Fatalf("end: %v", err)
	}
	if _, err := msgSvc.SendMessage(context.Background(), freelancerID, started.ID, dto.SendMessageRequest{ContentText: "late"}); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("expected channel closed, got %v", err)
	}
	if _, err := msgSvc.GetMessages(context.Background(), clientID, started.ID, "", 20, "before"); err != nil {
		t.Fatalf("read history after end: %v", err)
	}
	if _, err := msgSvc.EditMessage(context.Background(), clientID, started.ID, msg.ID, dto.EditMessageRequest{ContentText: "edit"}); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("edit after end: expected closed, got %v", err)
	}
	if _, err := msgSvc.DeleteMessage(context.Background(), clientID, started.ID, msg.ID); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("delete after end: expected closed, got %v", err)
	}
	if _, err := NewReactionService(db, nil).AddReaction(context.Background(), clientID, started.ID, msg.ID, "👍"); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("reaction after end: expected closed, got %v", err)
	}
	if _, err := NewPinService(db, nil).PinMessage(context.Background(), clientID, started.ID, msg.ID); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("pin after end: expected closed, got %v", err)
	}
	if _, err := msgSvc.SendMessage(context.Background(), clientID, started.ID, dto.SendMessageRequest{ContentText: "via guard"}); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("expected closed guard, got %v", err)
	}
	if _, _, err := requireWritableChannel(context.Background(), db, started.ID, clientID); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("writable guard after end: expected closed, got %v", err)
	}
}

func TestTemporaryChatClosedWhenApplicationOrQuestTerminal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		appStatus string
		questID   bool
	}{
		{"application-rejected", "rejected", false},
		{"quest-cancelled", "pending", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTempChatTestDB(t)
			questID, appID, clientID, _ := seedTempChatFixture(t, db, "pending", "open")
			channelSvc := NewChannelService(db, nil)
			msgSvc := NewMessageService(db, nil)
			started, err := channelSvc.StartTemporaryChat(context.Background(), clientID, appID)
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			if tc.questID {
				if err := db.Model(&tempTestQuest{}).Where("id = ?", questID).Update("status", "cancelled").Error; err != nil {
					t.Fatalf("update quest: %v", err)
				}
			} else {
				if err := db.Model(&tempTestApplication{}).Where("id = ?", appID).Update("status", tc.appStatus).Error; err != nil {
					t.Fatalf("update application: %v", err)
				}
			}
			if _, err := msgSvc.SendMessage(context.Background(), clientID, started.ID, dto.SendMessageRequest{ContentText: "blocked"}); !errors.Is(err, ErrChannelClosed) {
				t.Fatalf("expected closed, got %v", err)
			}
		})
	}
}

func TestWritableChannel_NonTemporaryUnaffected(t *testing.T) {
	db := newTempChatTestDB(t)
	userID := uuid.New()
	now := time.Now().UTC()
	for _, tc := range []struct {
		id   string
		kind models.ChannelType
	}{
		{"quest-q1", models.ChannelTypeQuest},
		{"dm-1", models.ChannelTypeDM},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			ch := models.ChatChannel{ID: tc.id, Type: tc.kind, Name: tc.id, CreatedAt: now, UpdatedAt: now}
			if err := db.Create(&ch).Error; err != nil {
				t.Fatalf("create channel: %v", err)
			}
			member := models.ChannelMember{ID: uuid.New(), ChannelID: tc.id, UserID: userID, Role: models.MemberRoleClient, JoinedAt: now}
			if err := db.Create(&member).Error; err != nil {
				t.Fatalf("create member: %v", err)
			}
			if _, err := NewMessageService(db, nil).SendMessage(context.Background(), userID, tc.id, dto.SendMessageRequest{ContentText: "ok"}); err != nil {
				t.Fatalf("expected writable %s channel, got %v", tc.kind, err)
			}
		})
	}
}

func TestTemporaryChat_PartyNonLeaderDenied(t *testing.T) {
	db := newTempChatTestDB(t)
	questID, appID, clientID, leaderID := seedTempChatFixture(t, db, "pending", "open")
	partyID, extraMemberID, secondExtraMemberID := uuid.New(), uuid.New(), uuid.New()
	if err := db.Model(&tempTestApplication{}).Where("id = ?", appID).Update("party_id", partyID).Error; err != nil {
		t.Fatalf("set party: %v", err)
	}
	if err := db.Exec(`CREATE TABLE party_members (
		id text PRIMARY KEY,
		party_id text NOT NULL,
		user_id text NOT NULL,
		role text NOT NULL,
		status text NOT NULL
	)`).Error; err != nil {
		t.Fatalf("create party_members: %v", err)
	}
	for _, row := range []struct {
		userID uuid.UUID
		role   string
	}{
		{leaderID, "leader"},
		{extraMemberID, "member"},
		{secondExtraMemberID, "member"},
	} {
		if err := db.Exec(
			`INSERT INTO party_members (id, party_id, user_id, role, status) VALUES (?, ?, ?, ?, ?)`,
			uuid.NewString(), partyID, row.userID, row.role, "active",
		).Error; err != nil {
			t.Fatalf("seed party member: %v", err)
		}
	}

	channelSvc := NewChannelService(db, nil)
	messageSvc := NewMessageService(db, nil)
	started, err := channelSvc.StartTemporaryChat(context.Background(), clientID, appID)
	if err != nil {
		t.Fatalf("start party temp chat: %v", err)
	}

	var members []models.ChannelMember
	if err := db.Where("channel_id = ?", started.ID).Find(&members).Error; err != nil {
		t.Fatalf("load members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("expected client + applying leader only, got %d members", len(members))
	}
	seen := map[uuid.UUID]bool{}
	for _, m := range members {
		seen[m.UserID] = true
	}
	if !seen[clientID] || !seen[leaderID] {
		t.Fatalf("expected client and applying leader, got %v", seen)
	}
	if seen[extraMemberID] || seen[secondExtraMemberID] {
		t.Fatal("active non-leader party members must not join the temporary chat")
	}

	if _, err := messageSvc.GetMessages(context.Background(), extraMemberID, started.ID, "", 20, "before"); !errors.Is(err, ErrNotChannelMember) {
		t.Fatalf("non-leader read: expected ErrNotChannelMember, got %v", err)
	}
	if _, err := messageSvc.SendMessage(context.Background(), extraMemberID, started.ID, dto.SendMessageRequest{ContentText: "should fail"}); !errors.Is(err, ErrNotChannelMember) {
		t.Fatalf("non-leader send: expected ErrNotChannelMember, got %v", err)
	}
	if _, err := channelSvc.GetChannelInfo(context.Background(), extraMemberID, started.ID); !errors.Is(err, ErrNotChannelMember) {
		t.Fatalf("non-leader info: expected ErrNotChannelMember, got %v", err)
	}
	_ = questID
}
