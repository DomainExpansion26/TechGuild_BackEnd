package controller

import (
	"context"
	"errors"
	profiledto "techguild-backend/modules/profile/dto"
	profilesvc "techguild-backend/modules/profile/service"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

type SettingsController struct {
	cfg *config.Config
}

func NewSettingsController(cfg *config.Config) *SettingsController {
	return &SettingsController{cfg: cfg}
}

func (c *SettingsController) GetAccountSettingsHandler(ctx context.Context, input *profiledto.GetAccountSettingsInput) (*profiledto.GetAccountSettingsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	accountSettings, err := profileService.GetAccountSettings(userID)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.GetAccountSettingsOutput{
		Body: *accountSettings,
	}, nil
}

func (c *SettingsController) UpdateAccountSettingsHandler(ctx context.Context, input *profiledto.UpdateAccountSettingsInput) (*profiledto.UpdateAccountSettingsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	currentSessionID, err := utils.GetSessionIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.UpdateAccountSettings(userID, input.Body, currentSessionID); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdateAccountSettingsOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "account settings updated successfully",
		},
	}, nil
}

func (c *SettingsController) RequestEmailChangeHandler(ctx context.Context, input *profiledto.RequestEmailChangeInput) (*profiledto.RequestEmailChangeOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	ip, _ := utils.GetClientIPFromContext(ctx)
	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.RequestEmailChange(userID, input.Body, ip); err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) || errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, mapProfileError(err)
	}

	return &profiledto.RequestEmailChangeOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "Verification email sent to new address",
		},
	}, nil
}

func (c *SettingsController) VerifyEmailChangeHandler(ctx context.Context, input *profiledto.VerifyEmailChangeInput) (*profiledto.VerifyEmailChangeOutput, error) {
	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.VerifyEmailChange(input.Token); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.VerifyEmailChangeOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "Email changed successfully",
		},
	}, nil
}

func (c *SettingsController) GetNotificationsHandler(ctx context.Context, input *profiledto.GetNotificationsInput) (*profiledto.GetNotificationsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	settings, err := profileService.GetNotifications(userID)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.GetNotificationsOutput{Body: *settings}, nil
}

func (c *SettingsController) UpdateNotificationsHandler(ctx context.Context, input *profiledto.UpdateNotificationsInput) (*profiledto.UpdateNotificationsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.UpdateNotifications(userID, input.Body); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdateNotificationsOutput{
		Body: profiledto.SettingsUpdateResponse{Message: "notification settings updated successfully"},
	}, nil
}

func (c *SettingsController) GetPrivacySettingsHandler(ctx context.Context, input *profiledto.GetPrivacySettingsInput) (*profiledto.GetPrivacySettingsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	profileService := profilesvc.NewProfileService(c.cfg)
	privacySettings, err := profileService.GetPrivacySettings(userID)
	if err != nil {
		return nil, mapProfileError(err)
	}
	return &profiledto.GetPrivacySettingsOutput{Body: *privacySettings}, nil
}

func (c *SettingsController) UpdatePrivacySettingsHandler(ctx context.Context, input *profiledto.UpdatePrivacyInput) (*profiledto.UpdatePrivacyOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.UpdatePrivacySettings(userID, input.Body); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdatePrivacyOutput{Body: profiledto.SettingsUpdateResponse{Message: "privacy settings updated successfully"}}, nil
}

func (c *SettingsController) ExportPrivacyDataHandler(ctx context.Context, input *profiledto.ExportPrivacyDataInput) (*profiledto.ExportPrivacyDataOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	exportData, err := profileService.ExportAccountData(userID)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.ExportPrivacyDataOutput{Body: *exportData}, nil
}

func (c *SettingsController) GetBillingSettingsHandler(ctx context.Context, input *profiledto.GetBillingSettingsInput) (*profiledto.GetBillingSettingsOutput, error) {
	return nil, huma.Error501NotImplemented("billing settings are not implemented yet")
}

func (c *SettingsController) UpdatePayoutMethodHandler(ctx context.Context, input *profiledto.UpdatePayoutMethodInput) (*profiledto.UpdatePayoutMethodOutput, error) {
	return nil, huma.Error501NotImplemented("payout method is not implemented yet")
}

func (c *SettingsController) UpdatePayoutScheduleHandler(ctx context.Context, input *profiledto.UpdatePayoutScheduleInput) (*profiledto.UpdatePayoutScheduleOutput, error) {
	return nil, huma.Error501NotImplemented("payout schedule is not implemented yet")
}

func (c *SettingsController) DeactivateAccountHandler(ctx context.Context, input *profiledto.DeactivateAccountInput) (*profiledto.DeactivateAccountOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.DeactivateAccount(userID, input.Body); err != nil {
		return nil, mapProfileError(err)
	}
	return &profiledto.DeactivateAccountOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "account deactivated. log in within 30 days to reactivate, or it will be permanently deleted",
		},
	}, nil
}

func (c *SettingsController) DeleteAccountHandler(ctx context.Context, input *profiledto.DeleteAccountInput) (*profiledto.DeleteAccountOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.DeleteAccountPermanently(userID, input.Body.Password); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.DeleteAccountOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "account permanently deleted",
		},
	}, nil
}

func (c *SettingsController) GetSessionsHandler(ctx context.Context, input *profiledto.GetSessionsInput) (*profiledto.GetSessionsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	currentSessionID, err := utils.GetSessionIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)

	sessions, err := profileService.GetSessions(userID, currentSessionID)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.GetSessionsOutput{
		Body: *sessions,
	}, nil
}

func (c *SettingsController) RevokeSessionHandler(ctx context.Context, input *profiledto.RevokeSessionInput) (*profiledto.RevokeSessionOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	currentSessionID, err := utils.GetSessionIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.RevokeSession(userID, currentSessionID, input.ID); err != nil {
		return nil, mapProfileError(err)
	}
	return &profiledto.RevokeSessionOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "session revoked successfully",
		},
	}, nil
}

func (c *SettingsController) SignOutOtherSessionsHandler(ctx context.Context, input *profiledto.SignOtherSessionsInput) (*profiledto.SignOtherSessionsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	currentSessionID, err := utils.GetSessionIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.SignOutOtherSessions(userID, currentSessionID); err != nil {
		return nil, mapProfileError(err)
	}
	return &profiledto.SignOtherSessionsOutput{
		Body: profiledto.SettingsUpdateResponse{
			Message: "signed out of all other sessions successfully",
		},
	}, nil
}
