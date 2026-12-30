package service

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"techguild-backend/database/postgres"
	"techguild-backend/models"

	chatmodels "techguild-chat/models"
)

func TestPartyChatChannelSyncAddsAndRemovesMembers(t *testing.T) {
	setupPartyInvitationTestDB(t)
	if err := postgres.DB.AutoMigrate(
		&chatmodels.ChatChannel{},
		&chatmodels.ChannelMember{},
		&chatmodels.CommunicationRecord{},
		&chatmodels.MessageReaction{},
	); err != nil {
		t.Fatalf("auto-migrate chat schema: %v", err)
	}

	svc := NewPartyService()
	leader := party101User(t, "leader-chat")
	member := party101User(t, "member-chat")
	party := party101Party(t, leader.ID)

	now := time.Now()
	for _, m := range []models.PartyMember{
		{PartyID: party.ID, UserID: leader.ID, Role: models.PartyRoleLeader, Status: models.MemberActive, JoinedAt: &now},
		{PartyID: party.ID, UserID: member.ID, Role: models.PartyRoleMember, Status: models.MemberActive, JoinedAt: &now},
	} {
		if err := postgres.DB.Create(&m).Error; err != nil {
			t.Fatalf("seed party member: %v", err)
		}
	}

	svc.syncPartyChatChannel(party.ID)

	channelID := "party-" + party.ID.String()
	memberCount := func(userID uuid.UUID) int64 {
		t.Helper()
		var n int64
		if err := postgres.DB.Model(&chatmodels.ChannelMember{}).
			Where("channel_id = ? AND user_id = ?", channelID, userID).
			Count(&n).Error; err != nil {
			t.Fatalf("count channel member: %v", err)
		}
		return n
	}
	if memberCount(leader.ID) != 1 || memberCount(member.ID) != 1 {
		t.Fatalf("expected leader and member in party channel, got leader=%d member=%d", memberCount(leader.ID), memberCount(member.ID))
	}

	if err := svc.RemoveMember(leader.ID.String(), party.ID.String(), member.ID.String()); err != nil {
		t.Fatalf("remove member: %v", err)
	}
	if memberCount(leader.ID) != 1 || memberCount(member.ID) != 0 {
		t.Fatalf("expected removed member pruned from party channel, got leader=%d member=%d", memberCount(leader.ID), memberCount(member.ID))
	}
}
