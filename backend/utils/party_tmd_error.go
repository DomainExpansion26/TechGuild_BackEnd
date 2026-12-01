package utils

import (
	"errors"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/apperrors"
)

// MapPartyTMDError maps Party TMD / attachment domain errors to huma HTTP errors.
func MapPartyTMDError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrPartyTMDForbidden):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, apperrors.ErrPartyTMDQuestNotFound),
		errors.Is(err, apperrors.ErrPartyTMDMilestoneNotFound),
		errors.Is(err, apperrors.ErrAttachmentNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, apperrors.ErrPartyTMDAssignmentState):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, apperrors.ErrPartyTMDMemberInvalid),
		errors.Is(err, apperrors.ErrPartyTMDInvalidAssignee),
		errors.Is(err, apperrors.ErrPartyTMDInvalidDateRange),
		errors.Is(err, apperrors.ErrPartyTMDInvalidStatus),
		errors.Is(err, apperrors.ErrPartyTMDNoMembers),
		errors.Is(err, apperrors.ErrInvalidUserID):
		return huma.Error400BadRequest(err.Error())
	}
	return huma.Error500InternalServerError(err.Error())
}
