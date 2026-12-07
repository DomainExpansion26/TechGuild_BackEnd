package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	partydto "techguild-backend/modules/party/dto"
	partysvc "techguild-backend/modules/party/service"

	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

// ---------- Party CRUD ----------

func CreatePartyHandler(ctx context.Context, input *partydto.CreatePartyInput) (*partydto.CreatePartyOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	res, err := partyService.CreateParty(userID, input.Body)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.CreatePartyOutput{Body: *res}, nil
}

func UpdatePartyHandler(ctx context.Context, input *partydto.UpdatePartyInput) (*partydto.UpdatePartyOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.UpdateParty(userID, input.ID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.UpdatePartyOutput{Body: partydto.MessageResponse{Message: "Party updated successfully"}}, nil
}

func DeletePartyHandler(ctx context.Context, input *partydto.DeletePartyInput) (*partydto.DeletePartyOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.DeleteParty(userID, input.ID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.DeletePartyOutput{Body: partydto.MessageResponse{Message: "Party deleted successfully"}}, nil
}

// By PartyID
func GetPartyHandler(ctx context.Context, input *partydto.GetPartyInput) (*partydto.GetPartyOutput, error) {
	partyService := partysvc.NewPartyService()

	res, err := partyService.GetParty(input.ID)
	if err != nil {
		return nil, huma.Error404NotFound(err.Error())
	}

	return &partydto.GetPartyOutput{
		Body: *res,
	}, nil
}

// Available Parties
func GetMyPartiesHandler(ctx context.Context, input *partydto.GetMyPartiesInput) (*partydto.GetMyPartiesOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	res, err := partyService.GetMyParties(userID)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.GetMyPartiesOutput{Body: *res}, nil
}

func GetAvailablePartiesHandler(ctx context.Context, input *partydto.GetAvailablePartiesInput) (*partydto.GetAvailablePartiesOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()

	res, err := partyService.GetAvailableParties(
		userID,
		input.Search,
		input.Page,
		input.Limit,
	)
	if err != nil {
		if errors.Is(err, apperrors.ErrIndividualAccountRequired) ||
			errors.Is(err, apperrors.ErrActiveAccountRequired) {
			return nil, huma.Error403Forbidden(err.Error())
		}

		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.GetAvailablePartiesOutput{
		Body: *res,
	}, nil
}

// new
func GetPartyInvitationsHandler(
	ctx context.Context,
	input *partydto.GetPartyInvitationsInput,
) (*partydto.GetPartyInvitationsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()

	res, err := partyService.GetInvitations(userID, input.PartyID)
	if err != nil {
		if err.Error() == "unauthorized" {
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error404NotFound(err.Error())
	}

	return &partydto.GetPartyInvitationsOutput{
		Body: *res,
	}, nil
}

// ---------- Members ----------

func InviteMemberHandler(ctx context.Context, input *partydto.InviteMemberInput) (*partydto.InviteMemberOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.InviteMember(userID, input.PartyID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.InviteMemberOutput{Body: partydto.MessageResponse{Message: "Invitation sent successfully"}}, nil
}

func AcceptInvitationHandler(ctx context.Context, input *partydto.AcceptInvitationInput) (*partydto.AcceptInvitationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.AcceptInvitation(userID, input.InvitationID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.AcceptInvitationOutput{Body: partydto.MessageResponse{Message: "Invitation accepted successfully"}}, nil
}

func RejectInvitationHandler(ctx context.Context, input *partydto.RejectInvitationInput) (*partydto.RejectInvitationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.RejectInvitation(userID, input.InvitationID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.RejectInvitationOutput{Body: partydto.MessageResponse{Message: "Invitation rejected successfully"}}, nil
}

func RemoveMemberHandler(ctx context.Context, input *partydto.RemoveMemberInput) (*partydto.RemoveMemberOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.RemoveMember(userID, input.PartyID, input.MemberID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.RemoveMemberOutput{Body: partydto.MessageResponse{Message: "Member removed successfully"}}, nil
}

func LeavePartyHandler(ctx context.Context, input *partydto.LeavePartyInput) (*partydto.LeavePartyOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.LeaveParty(userID, input.PartyID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.LeavePartyOutput{Body: partydto.MessageResponse{Message: "Left Party successfully"}}, nil
}

// new
func GetPartyMembersHandler(
	ctx context.Context,
	input *partydto.GetPartyMembersInput,
) (*partydto.GetPartyMembersOutput, error) {
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()

	res, err := partyService.GetMembers(input.PartyID)
	if err != nil {
		return nil, huma.Error404NotFound(err.Error())
	}

	return &partydto.GetPartyMembersOutput{
		Body: *res,
	}, nil
}

// ---------- Portfolio ----------

func CreatePortfolioHandler(ctx context.Context, input *partydto.CreatePortfolioInput) (*partydto.CreatePortfolioOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.CreatePortfolio(userID, input.PartyID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.CreatePortfolioOutput{Body: partydto.MessageResponse{Message: "Portfolio created successfully"}}, nil
}

func UpdatePortfolioHandler(ctx context.Context, input *partydto.UpdatePortfolioInput) (*partydto.UpdatePortfolioOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.UpdatePortfolio(userID, input.PortfolioID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.UpdatePortfolioOutput{Body: partydto.MessageResponse{Message: "Portfolio updated successfully"}}, nil
}

func DeletePortfolioHandler(ctx context.Context, input *partydto.DeletePortfolioInput) (*partydto.DeletePortfolioOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.DeletePortfolio(userID, input.PortfolioID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.DeletePortfolioOutput{Body: partydto.MessageResponse{Message: "Portfolio deleted successfully"}}, nil
}

// new
func GetPartyPortfolioHandler(
	ctx context.Context,
	input *partydto.GetPartyPortfolioInput,
) (*partydto.GetPartyPortfolioOutput, error) {
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()

	res, err := partyService.GetPortfolio(input.PartyID)
	if err != nil {
		return nil, huma.Error404NotFound(err.Error())
	}

	return &partydto.GetPartyPortfolioOutput{
		Body: *res,
	}, nil
}

// ---------- Skills ----------

func AddSkillHandler(ctx context.Context, input *partydto.AddSkillInput) (*partydto.AddSkillOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.AddSkill(userID, input.PartyID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.AddSkillOutput{Body: partydto.MessageResponse{Message: "Skill added successfully"}}, nil
}

func UpdateSkillHandler(ctx context.Context, input *partydto.UpdateSkillInput) (*partydto.UpdateSkillOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.UpdateSkill(userID, input.SkillID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.UpdateSkillOutput{Body: partydto.MessageResponse{Message: "Skill updated successfully"}}, nil
}

func DeleteSkillHandler(ctx context.Context, input *partydto.DeleteSkillInput) (*partydto.DeleteSkillOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()
	if err := partyService.DeleteSkill(userID, input.SkillID); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &partydto.DeleteSkillOutput{Body: partydto.MessageResponse{Message: "Skill deleted successfully"}}, nil
}

// new
func GetPartySkillsHandler(
	ctx context.Context,
	input *partydto.GetPartySkillsInput,
) (*partydto.GetPartySkillsOutput, error) {
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	partyService := partysvc.NewPartyService()

	res, err := partyService.GetSkills(input.PartyID)
	if err != nil {
		return nil, huma.Error404NotFound(err.Error())
	}

	return &partydto.GetPartySkillsOutput{
		Body: *res,
	}, nil
}
