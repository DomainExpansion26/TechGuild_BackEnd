package service

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	partydto "techguild-backend/modules/party/dto"
)

func party101User(t *testing.T, tag string) models.User {
	t.Helper()
	u := models.User{
		FirstName:     tag,
		Email:         tag + "-" + uuid.NewString() + "@example.com",
		Status:        models.StatusActive,
		EmailVerified: true,
	}
	if err := postgres.DB.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return u
}

func party101Party(t *testing.T, leaderID uuid.UUID) models.Party {
	t.Helper()
	p := models.Party{Name: "Party101", Slug: "party101-" + uuid.NewString()[:8], LeaderID: leaderID}
	if err := postgres.DB.Create(&p).Error; err != nil {
		t.Fatalf("seed party: %v", err)
	}
	return p
}

func countActivePendingInvites(t *testing.T, partyID, userID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := postgres.DB.Model(&models.PartyInvitation{}).
		Where("party_id = ? AND invited_user_id = ? AND status = ? AND expires_at > ?",
			partyID, userID, models.InvitationPending, time.Now()).
		Count(&n).Error; err != nil {
		t.Fatalf("count pending invitations: %v", err)
	}
	return n
}

// PARTY-101 #1: a rejected/expired invite must not block a fresh invite, and a
// live pending invite must still prevent duplicates.
func TestInviteMember_ReInviteAfterRejectedAndExpired(t *testing.T) {
	setupPartyInvitationTestDB(t)
	svc := NewPartyService()

	leader := party101User(t, "leader")
	invitee := party101User(t, "invitee")
	party := party101Party(t, leader.ID)

	// A rejected invitation must not block re-inviting.
	if err := postgres.DB.Create(&models.PartyInvitation{
		PartyID:       party.ID,
		InvitedByID:   leader.ID,
		InvitedUserID: invitee.ID,
		Status:        models.InvitationRejected,
		ExpiresAt:     time.Now().Add(-time.Hour),
	}).Error; err != nil {
		t.Fatalf("seed rejected invitation: %v", err)
	}
	if err := svc.InviteMember(leader.ID.String(), party.ID.String(), partydto.InviteMemberRequest{UserID: invitee.ID.String()}); err != nil {
		t.Fatalf("re-invite after a rejection must succeed: %v", err)
	}
	if n := countActivePendingInvites(t, party.ID, invitee.ID); n != 1 {
		t.Fatalf("active pending invites after re-invite = %d, want 1", n)
	}

	// A duplicate while one is still live must be rejected.
	if err := svc.InviteMember(leader.ID.String(), party.ID.String(), partydto.InviteMemberRequest{UserID: invitee.ID.String()}); err == nil {
		t.Fatal("a duplicate pending invitation must be rejected")
	}
	if n := countActivePendingInvites(t, party.ID, invitee.ID); n != 1 {
		t.Fatalf("active pending invites after duplicate attempt = %d, want 1", n)
	}

	// A stale pending invite (expiry passed) must also allow a re-invite.
	if err := postgres.DB.Model(&models.PartyInvitation{}).
		Where("party_id = ? AND invited_user_id = ? AND status = ?", party.ID, invitee.ID, models.InvitationPending).
		Update("expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatalf("expire pending invitation: %v", err)
	}
	if err := svc.InviteMember(leader.ID.String(), party.ID.String(), partydto.InviteMemberRequest{UserID: invitee.ID.String()}); err != nil {
		t.Fatalf("re-invite after pending expiry must succeed: %v", err)
	}
	if n := countActivePendingInvites(t, party.ID, invitee.ID); n != 1 {
		t.Fatalf("active pending invites after stale re-invite = %d, want 1", n)
	}
}

// PARTY-101 #2: accepting an expired invitation is rejected and the row is
// transitioned to expired.
func TestAcceptInvitation_ExpiredIsRejectedAndMarked(t *testing.T) {
	setupPartyInvitationTestDB(t)
	svc := NewPartyService()

	leader := party101User(t, "leaderB")
	invitee := party101User(t, "inviteeB")
	party := party101Party(t, leader.ID)

	inv := &models.PartyInvitation{
		PartyID:       party.ID,
		InvitedByID:   leader.ID,
		InvitedUserID: invitee.ID,
		Status:        models.InvitationPending,
		ExpiresAt:     time.Now().Add(-time.Minute),
	}
	if err := postgres.DB.Create(inv).Error; err != nil {
		t.Fatalf("seed expired invitation: %v", err)
	}

	if err := svc.AcceptInvitation(invitee.ID.String(), inv.ID.String()); err == nil {
		t.Fatal("accepting an expired invitation must be rejected")
	}

	var reloaded models.PartyInvitation
	if err := postgres.DB.Where("id = ?", inv.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload invitation: %v", err)
	}
	if reloaded.Status != models.InvitationExpired {
		t.Fatalf("status after expired accept = %q, want %q", reloaded.Status, models.InvitationExpired)
	}
}

// PARTY-101 #3: if AddMember fails, the invitation acceptance must roll back.
func TestAcceptInvitation_RollsBackOnAddMemberFailure(t *testing.T) {
	setupPartyInvitationTestDB(t)
	svc := NewPartyService()

	leader := party101User(t, "leaderC")
	invitee := party101User(t, "inviteeC")
	party := party101Party(t, leader.ID)

	inv := &models.PartyInvitation{
		PartyID:       party.ID,
		InvitedByID:   leader.ID,
		InvitedUserID: invitee.ID,
		Status:        models.InvitationPending,
		ExpiresAt:     time.Now().Add(time.Hour),
	}
	if err := postgres.DB.Create(inv).Error; err != nil {
		t.Fatalf("seed invitation: %v", err)
	}

	// Make the member insert fail so the accept transaction must roll back.
	if err := postgres.DB.Migrator().DropTable(&models.PartyMember{}); err != nil {
		t.Fatalf("drop party_members: %v", err)
	}

	if err := svc.AcceptInvitation(invitee.ID.String(), inv.ID.String()); err == nil {
		t.Fatal("accept must surface the member-insert failure")
	}

	var reloaded models.PartyInvitation
	if err := postgres.DB.Where("id = ?", inv.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload invitation: %v", err)
	}
	if reloaded.Status != models.InvitationPending {
		t.Fatalf("invitation status after rollback = %q, want %q", reloaded.Status, models.InvitationPending)
	}
}

// PARTY-101 #4: rejecting a non-pending invitation is refused; a pending one is
// still rejected normally.
func TestRejectInvitation_NonPendingIsRejected(t *testing.T) {
	setupPartyInvitationTestDB(t)
	svc := NewPartyService()

	leader := party101User(t, "leaderD")
	invitee := party101User(t, "inviteeD")
	party := party101Party(t, leader.ID)

	accepted := &models.PartyInvitation{
		PartyID:       party.ID,
		InvitedByID:   leader.ID,
		InvitedUserID: invitee.ID,
		Status:        models.InvitationAccepted,
		ExpiresAt:     time.Now().Add(time.Hour),
	}
	if err := postgres.DB.Create(accepted).Error; err != nil {
		t.Fatalf("seed accepted invitation: %v", err)
	}
	if err := svc.RejectInvitation(invitee.ID.String(), accepted.ID.String()); err == nil {
		t.Fatal("rejecting an already-processed invitation must be rejected")
	}
	var reloaded models.PartyInvitation
	if err := postgres.DB.Where("id = ?", accepted.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload accepted invitation: %v", err)
	}
	if reloaded.Status != models.InvitationAccepted {
		t.Fatalf("non-pending invitation was mutated by reject: %q", reloaded.Status)
	}

	pending := &models.PartyInvitation{
		PartyID:       party.ID,
		InvitedByID:   leader.ID,
		InvitedUserID: invitee.ID,
		Status:        models.InvitationPending,
		ExpiresAt:     time.Now().Add(time.Hour),
	}
	if err := postgres.DB.Create(pending).Error; err != nil {
		t.Fatalf("seed pending invitation: %v", err)
	}
	if err := svc.RejectInvitation(invitee.ID.String(), pending.ID.String()); err != nil {
		t.Fatalf("rejecting a pending invitation must succeed: %v", err)
	}
}

// PARTY-101 #5: the leader cannot remove themselves; a regular member can still
// be removed by the leader.
func TestRemoveMember_LeaderCannotRemoveSelf(t *testing.T) {
	setupPartyInvitationTestDB(t)
	svc := NewPartyService()

	leader := party101User(t, "leaderE")
	member := party101User(t, "memberE")
	party := party101Party(t, leader.ID)

	now := time.Now()
	rows := []models.PartyMember{
		{PartyID: party.ID, UserID: leader.ID, Role: models.PartyRoleLeader, Status: models.MemberActive, JoinedAt: &now},
		{PartyID: party.ID, UserID: member.ID, Role: models.PartyRoleMember, Status: models.MemberActive, JoinedAt: &now},
	}
	for i := range rows {
		if err := postgres.DB.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed party member: %v", err)
		}
	}

	if err := svc.RemoveMember(leader.ID.String(), party.ID.String(), leader.ID.String()); err == nil {
		t.Fatal("the leader must not be able to remove themselves")
	}

	if err := svc.RemoveMember(leader.ID.String(), party.ID.String(), member.ID.String()); err != nil {
		t.Fatalf("removing a regular member must succeed: %v", err)
	}
	var n int64
	if err := postgres.DB.Model(&models.PartyMember{}).
		Where("party_id = ? AND user_id = ?", party.ID, member.ID).
		Count(&n).Error; err != nil {
		t.Fatalf("count member: %v", err)
	}
	if n != 0 {
		t.Fatal("member row still present after removal")
	}
}
