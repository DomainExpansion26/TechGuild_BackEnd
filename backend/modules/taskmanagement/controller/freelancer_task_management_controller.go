package controller

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/apperrors"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	taskmanagementsvc "techguild-backend/modules/taskmanagement/service"
	"techguild-backend/utils"
)

type FreelancerTaskManagementController struct {
	service taskmanagementsvc.FreelancerTaskManagementService
}

func NewFreelancerTaskManagementController() *FreelancerTaskManagementController {
	return &FreelancerTaskManagementController{
		service: taskmanagementsvc.NewFreelancerTaskManagementService(),
	}
}

func NewFreelancerTaskManagementControllerWithService(svc taskmanagementsvc.FreelancerTaskManagementService) *FreelancerTaskManagementController {
	return &FreelancerTaskManagementController{service: svc}
}

var defaultFreelancerTMDController = &FreelancerTaskManagementController{}

// InitFreelancerTMDController builds the default controller lazily, after
// postgres.ConnectDatabase(), so the repository captures a non-nil DB handle.
func InitFreelancerTMDController() {
	if defaultFreelancerTMDController.service == nil {
		defaultFreelancerTMDController = NewFreelancerTaskManagementController()
	}
}

// SetFreelancerTaskManagementServiceForTesting injects a mock service in tests.
func SetFreelancerTaskManagementServiceForTesting(svc taskmanagementsvc.FreelancerTaskManagementService) {
	defaultFreelancerTMDController.service = svc
}

// 1. Summary
func GetFreelancerSummaryHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDSummaryInput) (*taskmanagementdto.FreelancerTMDSummaryOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.GetSummary(userID, input.QuestID)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDSummaryOutput{Body: *res}, nil
}

// 2. Active quests
func ListFreelancerActiveQuestsHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDActiveQuestsInput) (*taskmanagementdto.FreelancerTMDActiveQuestsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.ListActiveQuests(userID, input.Status, input.Sort, input.Page, input.Limit)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDActiveQuestsOutput{Body: *res}, nil
}

// 3. Quest dashboard
func GetFreelancerQuestDashboardHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDDashboardInput) (*taskmanagementdto.FreelancerTMDDashboardOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.GetQuestDashboard(userID, input.QuestID)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDDashboardOutput{Body: *res}, nil
}

// 4. Cross-quest activity feed
func ListFreelancerActivitiesHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDActivitiesInput) (*taskmanagementdto.FreelancerTMDActivitiesOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.ListActivities(userID, input.Days, input.Limit)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDActivitiesOutput{Body: *res}, nil
}

// 5. Verify deliverable (multipart)
func VerifyFreelancerDeliverableHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDVerifyInput) (*taskmanagementdto.FreelancerTMDVerifyOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	form := input.RawBody.Data()
	file := form.File
	res, err := defaultFreelancerTMDController.service.VerifyDeliverable(userID, input.MilestoneID, file, file.Filename, file.Size)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDVerifyOutput{Body: *res}, nil
}

// 6. Export package
func ExportFreelancerPackageHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDExportPackageInput) (*taskmanagementdto.FreelancerTMDExportPackageOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.ExportPackage(userID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDExportPackageOutput{
		Status: http.StatusCreated,
		Body:   *res,
	}, nil
}

// 7. Export library listing
func ListFreelancerExportedPackagesHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDExportedPackagesInput) (*taskmanagementdto.FreelancerTMDExportedPackagesOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.ListExportedPackages(userID, input.Status, input.Page, input.Limit)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDExportedPackagesOutput{Body: *res}, nil
}

// 8. Submit work
func SubmitFreelancerWorkHandler(ctx context.Context, input *taskmanagementdto.FreelancerTMDSubmitWorkInput) (*taskmanagementdto.FreelancerTMDSubmitWorkOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}
	res, err := defaultFreelancerTMDController.service.SubmitWork(userID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapFreelancerTMDError(err)
	}
	return &taskmanagementdto.FreelancerTMDSubmitWorkOutput{Body: *res}, nil
}

func mapFreelancerTMDError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrFreelancerTMDForbidden):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, apperrors.ErrFreelancerTMDQuestNotFound),
		errors.Is(err, apperrors.ErrFreelancerTMDMilestoneNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, apperrors.ErrFreelancerTMDInvalidFile),
		errors.Is(err, apperrors.ErrFreelancerTMDInvalidPackage),
		errors.Is(err, apperrors.ErrFreelancerTMDInvalidState),
		errors.Is(err, apperrors.ErrFreelancerTMDNoDeliverable),
		errors.Is(err, apperrors.ErrInvalidFileType):
		return huma.Error400BadRequest(err.Error())
	}
	return huma.Error500InternalServerError(err.Error())
}
