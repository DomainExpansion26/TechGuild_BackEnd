package services

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"techguild-chat/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type channelTestUser struct {
	ID        uuid.UUID `gorm:"type:text;primaryKey"`
	FirstName string
	LastName  string
	Email     string
}

func (channelTestUser) TableName() string { return "users" }

func newTemporaryChannelListTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newTempChatTestDB(t)
	stmts := []string{
		`ALTER TABLE quests ADD COLUMN budget_minor integer NOT NULL DEFAULT 0`,
		`ALTER TABLE quests ADD COLUMN timeline_days integer NOT NULL DEFAULT 0`,
		`CREATE TABLE users (
			id text PRIMARY KEY,
			first_name text,
			last_name text,
			email text
		)`,
		`CREATE TABLE quest_milestones (
			id text PRIMARY KEY,
			quest_id text
		)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("prepare channel list schema: %v", err)
		}
	}
	return db
}

func seedChannelTestUser(t *testing.T, db *gorm.DB, first, last string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	u := channelTestUser{ID: id, FirstName: first, LastName: last, Email: first + "@example.com"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return id
}

func seedTempChannelForList(t *testing.T, db *gorm.DB, clientID, counterpartID, questID, appID uuid.UUID, endedAt *time.Time) {
	t.Helper()
	now := time.Now().UTC()
	ch := models.ChatChannel{
		ID:            "temp-" + appID.String(),
		Type:          models.ChannelTypeTemporary,
		Name:          "Temporary: Website Redesign",
		QuestID:       &questID,
		ApplicationID: &appID,
		CreatedBy:     &clientID,
		EndedAt:       endedAt,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatalf("seed temp channel: %v", err)
	}
	members := []models.ChannelMember{
		{ID: uuid.New(), ChannelID: ch.ID, UserID: clientID, Role: models.MemberRoleClient, JoinedAt: now},
		{ID: uuid.New(), ChannelID: ch.ID, UserID: counterpartID, Role: models.MemberRoleMember, JoinedAt: now},
	}
	if err := db.Create(&members).Error; err != nil {
		t.Fatalf("seed temp members: %v", err)
	}
}

func TestListUserChannels_TemporarySeparate(t *testing.T) {
	db := newTemporaryChannelListTestDB(t)
	clientID := seedChannelTestUser(t, db, "Alice", "Client")
	applicantID := seedChannelTestUser(t, db, "Bob", "Builder")
	secondApplicantID := seedChannelTestUser(t, db, "Carol", "Coder")
	dmRecipientID := seedChannelTestUser(t, db, "Dave", "Direct")

	questID := uuid.New()
	if err := db.Create(&tempTestQuest{ID: questID, ClientID: clientID, Title: "Website Redesign", Status: "open"}).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	app1, app2 := uuid.New(), uuid.New()
	for _, app := range []tempTestApplication{
		{ID: app1, QuestID: questID, FreelancerID: applicantID, Status: "pending"},
		{ID: app2, QuestID: questID, FreelancerID: secondApplicantID, Status: "shortlisted"},
	} {
		if err := db.Create(&app).Error; err != nil {
			t.Fatalf("seed application: %v", err)
		}
	}

	now := time.Now().UTC()
	endedAt := now.Add(-time.Hour)
	seedTempChannelForList(t, db, clientID, applicantID, questID, app1, nil)
	seedTempChannelForList(t, db, clientID, secondApplicantID, questID, app2, &endedAt)

	dm := models.ChatChannel{ID: "dm-list-1", Type: models.ChannelTypeDM, Name: "DM: Dave Direct", CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&dm).Error; err != nil {
		t.Fatalf("seed dm channel: %v", err)
	}
	dmMembers := []models.ChannelMember{
		{ID: uuid.New(), ChannelID: dm.ID, UserID: clientID, Role: models.MemberRoleMember, JoinedAt: now},
		{ID: uuid.New(), ChannelID: dm.ID, UserID: dmRecipientID, Role: models.MemberRoleMember, JoinedAt: now},
	}
	if err := db.Create(&dmMembers).Error; err != nil {
		t.Fatalf("seed dm members: %v", err)
	}

	svc := NewChannelService(db, nil)
	res, err := svc.ListUserChannels(context.Background(), clientID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	if len(res.Temporary) != 2 {
		t.Fatalf("expected 2 temporary channels, got %d", len(res.Temporary))
	}
	if len(res.DM) != 1 || res.DM[0].ID != dm.ID {
		t.Fatalf("expected only DM channel in dm list, got %+v", res.DM)
	}
	for _, dmSummary := range res.DM {
		if dmSummary.Type == string(models.ChannelTypeTemporary) {
			t.Fatalf("temporary channel leaked into DM list: %+v", dmSummary)
		}
	}

	byID := make(map[string]int, len(res.Temporary))
	for i, summary := range res.Temporary {
		byID[summary.ID] = i
	}
	activeIdx, ok := byID["temp-"+app1.String()]
	if !ok {
		t.Fatalf("missing active temporary channel")
	}
	active := res.Temporary[activeIdx]
	if active.ApplicationID == nil || *active.ApplicationID != app1 {
		t.Fatalf("expected active application id %s, got %v", app1, active.ApplicationID)
	}
	if active.EndedAt != nil {
		t.Fatalf("expected active channel ended_at nil, got %v", active.EndedAt)
	}
	if active.Counterpart == nil || active.Counterpart.UserID != applicantID || active.Counterpart.FirstName != "Bob" || active.Counterpart.LastName != "Builder" {
		t.Fatalf("unexpected active counterpart: %+v", active.Counterpart)
	}
	if active.CounterpartID == nil || *active.CounterpartID != applicantID || active.CounterpartName != "Bob Builder" {
		t.Fatalf("expected flat counterpart fields, got id=%v name=%q", active.CounterpartID, active.CounterpartName)
	}
	assertJSONKeys(t, active, "counterpart_id", "counterpart_name", "application_id", "type")

	endedIdx, ok := byID["temp-"+app2.String()]
	if !ok {
		t.Fatalf("missing ended temporary channel")
	}
	ended := res.Temporary[endedIdx]
	if ended.EndedAt == nil {
		t.Fatalf("expected ended temporary channel to include ended_at")
	}
	if ended.Counterpart == nil || ended.Counterpart.UserID != secondApplicantID || ended.Counterpart.FirstName != "Carol" {
		t.Fatalf("unexpected ended counterpart: %+v", ended.Counterpart)
	}
	if ended.CounterpartID == nil || *ended.CounterpartID != secondApplicantID || ended.CounterpartName != "Carol Coder" {
		t.Fatalf("expected flat ended counterpart fields, got id=%v name=%q", ended.CounterpartID, ended.CounterpartName)
	}
	assertJSONKeys(t, ended, "counterpart_id", "counterpart_name", "ended_at")
}

func assertJSONKeys(t *testing.T, value interface{}, keys ...string) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	for _, key := range keys {
		if _, ok := obj[key]; !ok {
			t.Fatalf("expected JSON key %q in %s", key, data)
		}
	}
}

func TestGetChannelInfo_TemporaryContext(t *testing.T) {
	db := newTemporaryChannelListTestDB(t)
	clientID := seedChannelTestUser(t, db, "Alice", "Client")
	freelancerID := seedChannelTestUser(t, db, "Bob", "Builder")

	questID := uuid.New()
	if err := db.Create(&tempTestQuest{ID: questID, ClientID: clientID, Title: "Website Redesign", Status: "open"}).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	appID := uuid.New()
	if err := db.Create(&tempTestApplication{ID: appID, QuestID: questID, FreelancerID: freelancerID, Status: "pending"}).Error; err != nil {
		t.Fatalf("seed application: %v", err)
	}
	seedTempChannelForList(t, db, clientID, freelancerID, questID, appID, nil)
	tempChannelID := "temp-" + appID.String()

	svc := NewChannelService(db, nil)
	clientInfo, err := svc.GetChannelInfo(context.Background(), clientID, tempChannelID)
	if err != nil {
		t.Fatalf("client info: %v", err)
	}
	if clientInfo.ApplicationID == nil || *clientInfo.ApplicationID != appID {
		t.Fatalf("expected application id %s, got %v", appID, clientInfo.ApplicationID)
	}
	if clientInfo.ApplicationStatus != "pending" || clientInfo.QuestTitle != "Website Redesign" || clientInfo.QuestStatus != "open" {
		t.Fatalf("unexpected temporary context: %+v", clientInfo)
	}
	if clientInfo.Counterpart == nil || clientInfo.Counterpart.UserID != freelancerID || clientInfo.Counterpart.FirstName != "Bob" {
		t.Fatalf("unexpected client counterpart: %+v", clientInfo.Counterpart)
	}
	if clientInfo.CounterpartID == nil || *clientInfo.CounterpartID != freelancerID || clientInfo.CounterpartName != "Bob Builder" {
		t.Fatalf("expected flat client counterpart fields, got id=%v name=%q", clientInfo.CounterpartID, clientInfo.CounterpartName)
	}
	if !clientInfo.CanEnd {
		t.Fatal("expected client to be able to end active temporary chat")
	}
	assertJSONKeys(t, clientInfo, "counterpart_id", "counterpart_name", "application_id", "application_status", "quest_title", "quest_status", "can_end")

	freelancerInfo, err := svc.GetChannelInfo(context.Background(), freelancerID, tempChannelID)
	if err != nil {
		t.Fatalf("freelancer info: %v", err)
	}
	if freelancerInfo.CanEnd {
		t.Fatal("freelancer must not be able to end temporary chat")
	}
	if freelancerInfo.Counterpart == nil || freelancerInfo.Counterpart.UserID != clientID || freelancerInfo.Counterpart.FirstName != "Alice" {
		t.Fatalf("unexpected freelancer counterpart: %+v", freelancerInfo.Counterpart)
	}
	if freelancerInfo.CounterpartID == nil || *freelancerInfo.CounterpartID != clientID || freelancerInfo.CounterpartName != "Alice Client" {
		t.Fatalf("expected flat freelancer counterpart fields, got id=%v name=%q", freelancerInfo.CounterpartID, freelancerInfo.CounterpartName)
	}

	endedAt := time.Now().UTC()
	if err := db.Model(&models.ChatChannel{}).Where("id = ?", tempChannelID).Updates(map[string]interface{}{
		"ended_at": endedAt,
		"ended_by": clientID,
	}).Error; err != nil {
		t.Fatalf("end temp channel: %v", err)
	}
	endedInfo, err := svc.GetChannelInfo(context.Background(), clientID, tempChannelID)
	if err != nil {
		t.Fatalf("ended info: %v", err)
	}
	if endedInfo.EndedAt == nil || endedInfo.EndedBy == nil || *endedInfo.EndedBy != clientID {
		t.Fatalf("expected ended metadata, got ended_at=%v ended_by=%v", endedInfo.EndedAt, endedInfo.EndedBy)
	}
	if endedInfo.CanEnd {
		t.Fatal("ended temporary chat must not be endable")
	}

	now := time.Now().UTC()
	questChannel := models.ChatChannel{ID: "quest-" + questID.String(), Type: models.ChannelTypeQuest, Name: "Quest: Website Redesign", QuestID: &questID, CreatedBy: &clientID, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&questChannel).Error; err != nil {
		t.Fatalf("seed quest channel: %v", err)
	}
	if err := db.Create(&models.ChannelMember{ID: uuid.New(), ChannelID: questChannel.ID, UserID: clientID, Role: models.MemberRoleClient, JoinedAt: now}).Error; err != nil {
		t.Fatalf("seed quest member: %v", err)
	}
	questInfo, err := svc.GetChannelInfo(context.Background(), clientID, questChannel.ID)
	if err != nil {
		t.Fatalf("quest info: %v", err)
	}
	if questInfo.ApplicationID != nil || questInfo.ApplicationStatus != "" || questInfo.Counterpart != nil || questInfo.CanEnd || questInfo.EndedAt != nil || questInfo.QuestTitle != "" || questInfo.QuestStatus != "" {
		t.Fatalf("normal quest channel must not expose temporary metadata: %+v", questInfo)
	}
}
