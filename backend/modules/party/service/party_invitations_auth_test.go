package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// SEC-003 item 5: party invitation reads must be authorized. Only the party
// leader or an active member may list a party's invitations; any other
// authenticated user must be rejected instead of enumerating invited user IDs,
// invite messages, statuses and emails.

func setupPartyInvitationTestDB(t *testing.T) {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&models.User{},
		&models.Party{},
		&models.PartyMember{},
		&models.PartyInvitation{},
		&models.PartyPortfolio{},
		&models.PartySkill{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

type partyInviteFixture struct {
	partyID  uuid.UUID
	leaderID uuid.UUID
	memberID uuid.UUID
	outsider uuid.UUID
	removed  uuid.UUID
}

func seedPartyWithInvitation(t *testing.T) partyInviteFixture {
	t.Helper()

	f := partyInviteFixture{
		partyID:  uuid.New(),
		leaderID: uuid.New(),
		memberID: uuid.New(),
		outsider: uuid.New(),
		removed:  uuid.New(),
	}

	party := &models.Party{
		Name:     "Invite Auth Party",
		Slug:     "invite-auth-" + f.partyID.String()[:8],
		LeaderID: f.leaderID,
	}
	if err := postgres.DB.Create(party).Error; err != nil {
		t.Fatalf("seed party: %v", err)
	}
	// models.Party regenerates its primary key in BeforeCreate; member and
	// invitation rows must reference the created id, not the pre-set one.
	f.partyID = party.ID

	now := time.Now()
	members := []models.PartyMember{
		{PartyID: party.ID, UserID: f.memberID, Role: models.PartyRoleMember, Status: models.MemberActive, JoinedAt: &now},
		{PartyID: party.ID, UserID: f.removed, Role: models.PartyRoleMember, Status: models.MemberRemoved},
	}
	for i := range members {
		if err := postgres.DB.Create(&members[i]).Error; err != nil {
			t.Fatalf("seed party member: %v", err)
		}
	}

	invitation := &models.PartyInvitation{
		PartyID:       party.ID,
		InvitedByID:   f.leaderID,
		InvitedUserID: f.outsider,
		Message:       "PRIVATE INVITE MESSAGE",
		Status:        models.InvitationPending,
		ExpiresAt:     now.Add(48 * time.Hour),
	}
	if err := postgres.DB.Create(invitation).Error; err != nil {
		t.Fatalf("seed invitation: %v", err)
	}

	return f
}

func TestGetInvitations_OutsiderIsRejected(t *testing.T) {
	setupPartyInvitationTestDB(t)
	f := seedPartyWithInvitation(t)

	svc := NewPartyService()

	res, err := svc.GetInvitations(f.outsider.String(), f.partyID.String())
	if err == nil {
		t.Fatalf("an authenticated outsider must not list a party's invitations, got: %+v", res)
	}
	if res != nil {
		t.Fatalf("outsider must receive no invitation data, got: %+v", res)
	}
}

func TestGetInvitations_RemovedMemberIsRejected(t *testing.T) {
	setupPartyInvitationTestDB(t)
	f := seedPartyWithInvitation(t)

	svc := NewPartyService()

	if _, err := svc.GetInvitations(f.removed.String(), f.partyID.String()); err == nil {
		t.Fatal("a member whose membership is not active must not list invitations")
	}
}

func TestGetInvitations_LeaderIsAllowed(t *testing.T) {
	setupPartyInvitationTestDB(t)
	f := seedPartyWithInvitation(t)

	svc := NewPartyService()

	res, err := svc.GetInvitations(f.leaderID.String(), f.partyID.String())
	if err != nil {
		t.Fatalf("party leader must be able to list invitations, got: %v", err)
	}
	if res == nil || res.Total != 1 {
		t.Fatalf("leader must see the party's invitations, got: %+v", res)
	}
}

func TestGetInvitations_ActiveMemberIsAllowed(t *testing.T) {
	setupPartyInvitationTestDB(t)
	f := seedPartyWithInvitation(t)

	svc := NewPartyService()

	res, err := svc.GetInvitations(f.memberID.String(), f.partyID.String())
	if err != nil {
		t.Fatalf("active party member must be able to list invitations, got: %v", err)
	}
	if res == nil || res.Total != 1 {
		t.Fatalf("active member must see the party's invitations, got: %+v", res)
	}
}
