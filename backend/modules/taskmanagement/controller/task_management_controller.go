package controller

import (
	"context"
	"errors"
	"net/http"
	"techguild-backend/apperrors"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	taskmanagementsvc "techguild-backend/modules/taskmanagement/service"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/utils"
)

type TaskManagementController struct {
	service taskmanagementsvc.TaskManagementService
}

func NewTaskManagementController() *TaskManagementController {
	return &TaskManagementController{
		service: taskmanagementsvc.NewTaskManagementService(),
	}
}

func NewTaskManagementControllerWithService(svc taskmanagementsvc.TaskManagementService) *TaskManagementController {
	return &TaskManagementController{service: svc}
}

var defaultTMDController = &TaskManagementController{}

// InitTaskManagementController builds the default controller lazily.
// It must run after postgres.ConnectDatabase() so the repositories capture a
// non-nil postgres.DB; a package-level initializer would pin the nil handle.
func InitTaskManagementController() {
	if defaultTMDController.service == nil {
		defaultTMDController = NewTaskManagementController()
	}
}

// SetTaskManagementServiceForTesting allows unit tests to inject a mock service.
func SetTaskManagementServiceForTesting(svc taskmanagementsvc.TaskManagementService) {
	defaultTMDController.service = svc
}

// 1. GetTaskManagementMetricsHandler
func GetTaskManagementMetricsHandler(ctx context.Context, input *taskmanagementdto.TaskManagementMetricsInput) (*taskmanagementdto.TaskManagementMetricsOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.GetMetrics(clientID, input.QuestID)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.TaskManagementMetricsOutput{Body: *res}, nil
}

// 2. GetActiveQuestsHandler
func GetActiveQuestsHandler(ctx context.Context, input *taskmanagementdto.GetActiveQuestsInput) (*taskmanagementdto.ActiveQuestsListOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.GetActiveQuests(clientID, input.Status, input.Sort)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.ActiveQuestsListOutput{Body: *res}, nil
}

// 3. GetQuestDashboardHandler
func GetQuestDashboardHandler(ctx context.Context, input *taskmanagementdto.GetQuestDashboardInput) (*taskmanagementdto.QuestDashboardOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.GetQuestDashboard(clientID, input.QuestID)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.QuestDashboardOutput{Body: *res}, nil
}

// 4. GetQuestMilestonesTableHandler
func GetQuestMilestonesTableHandler(ctx context.Context, input *taskmanagementdto.GetQuestMilestonesTableInput) (*taskmanagementdto.QuestMilestonesTableOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.GetQuestMilestones(clientID, input.QuestID)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.QuestMilestonesTableOutput{Body: *res}, nil
}

// 5. AddMilestoneHandler
func AddMilestoneHandler(ctx context.Context, input *taskmanagementdto.AddMilestoneInput) (*taskmanagementdto.AddMilestoneOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.AddMilestone(clientID, input.QuestID, input.Body)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.AddMilestoneOutput{
		Status: http.StatusCreated,
		Body:   *res,
	}, nil
}

// 6. DeleteMilestoneTMDHandler
func DeleteMilestoneTMDHandler(ctx context.Context, input *taskmanagementdto.DeleteMilestoneTMDInput) (*taskmanagementdto.DeleteMilestoneTMDOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.DeleteMilestone(clientID, input.MilestoneID)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.DeleteMilestoneTMDOutput{Body: *res}, nil
}

// 7. GetMilestoneTasksHandler
func GetMilestoneTasksHandler(ctx context.Context, input *taskmanagementdto.GetMilestoneTasksInput) (*taskmanagementdto.MilestoneTasksOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.GetMilestoneTasks(clientID, input.MilestoneID)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.MilestoneTasksOutput{Body: *res}, nil
}

// 8. ApproveMilestoneTMDHandler
func ApproveMilestoneTMDHandler(ctx context.Context, input *taskmanagementdto.ApproveMilestoneTMDInput) (*taskmanagementdto.ApproveMilestoneTMDOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.ApproveMilestone(clientID, input.MilestoneID, input.Body.Feedback)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.ApproveMilestoneTMDOutput{Body: *res}, nil
}

// 9. CancelMilestoneApprovalTMDHandler
func CancelMilestoneApprovalTMDHandler(ctx context.Context, input *taskmanagementdto.CancelMilestoneApprovalTMDInput) (*taskmanagementdto.CancelMilestoneApprovalTMDOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.CancelMilestoneApproval(clientID, input.MilestoneID, input.Body.Reason)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.CancelMilestoneApprovalTMDOutput{Body: *res}, nil
}

// 10. ApproveQuestTMDHandler
func ApproveQuestTMDHandler(ctx context.Context, input *taskmanagementdto.ApproveQuestTMDInput) (*taskmanagementdto.ApproveQuestTMDOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.ApproveQuest(clientID, input.QuestID, input.Body)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.ApproveQuestTMDOutput{Body: *res}, nil
}

// 11. CancelQuestApprovalTMDHandler
func CancelQuestApprovalTMDHandler(ctx context.Context, input *taskmanagementdto.CancelQuestApprovalTMDInput) (*taskmanagementdto.CancelQuestApprovalTMDOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.CancelQuestApproval(clientID, input.QuestID, input.Body.Reason)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.CancelQuestApprovalTMDOutput{Body: *res}, nil
}

// 12. GetQuestActivitiesTMDHandler
func GetQuestActivitiesTMDHandler(ctx context.Context, input *taskmanagementdto.GetQuestActivitiesTMDInput) (*taskmanagementdto.QuestActivitiesTMDOutput, error) {
	clientID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.GetQuestActivities(clientID, input.QuestID, input.Days, input.Limit, input.Offset)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.QuestActivitiesTMDOutput{Body: *res}, nil
}

// 13. CreateMilestoneTaskHandler
func CreateMilestoneTaskHandler(ctx context.Context, input *taskmanagementdto.CreateMilestoneTaskInput) (*taskmanagementdto.CreateMilestoneTaskOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.CreateMilestoneTask(userID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.CreateMilestoneTaskOutput{
		Status: http.StatusCreated,
		Body:   *res,
	}, nil
}

// 14. UpdateTaskStatusHandler
func UpdateTaskStatusHandler(ctx context.Context, input *taskmanagementdto.UpdateTaskStatusInput) (*taskmanagementdto.UpdateTaskStatusOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	res, err := defaultTMDController.service.UpdateTaskStatus(userID, input.TaskID, input.Body.Status)
	if err != nil {
		return nil, mapTMDError(err)
	}

	return &taskmanagementdto.UpdateTaskStatusOutput{Body: *res}, nil
}

func mapTMDError(err error) error {
	if errors.Is(err, apperrors.ErrTMDUnauthorized) {
		return huma.Error403Forbidden(err.Error())
	}
	if errors.Is(err, apperrors.ErrTMDDeprecated) {
		return huma.Error410Gone(err.Error())
	}
	if errors.Is(err, apperrors.ErrTMDQuestNotFound) ||
		errors.Is(err, apperrors.ErrTMDMilestoneNotFound) ||
		errors.Is(err, apperrors.ErrTMDTaskNotFound) {
		return huma.Error404NotFound(err.Error())
	}
	if errors.Is(err, apperrors.ErrTMDHoldInvariant) {
		return huma.Error500InternalServerError(err.Error())
	}
	if errors.Is(err, apperrors.ErrTMDAllMilestonesNotDone) ||
		errors.Is(err, apperrors.ErrTMDInvalidMilestoneStatus) ||
		errors.Is(err, apperrors.ErrTMDQuestNotCompleted) ||
		errors.Is(err, apperrors.ErrTMDInvalidRating) ||
		errors.Is(err, apperrors.ErrTMDReasonRequired) ||
		errors.Is(err, apperrors.ErrTMDInvalidStatus) ||
		errors.Is(err, apperrors.ErrTMDInvalidAssignee) ||
		errors.Is(err, apperrors.ErrTMDQuestFundsAlreadyWithdrawn) {
		return huma.Error400BadRequest(err.Error())
	}
	return huma.Error400BadRequest(err.Error())
}
