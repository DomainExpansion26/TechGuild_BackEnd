package controller

import (
	"context"
	"errors"
	"net/http"
	"techguild-backend/apperrors"
	guildhalldto "techguild-backend/modules/guildhall/dto"
	guildhallsvc "techguild-backend/modules/guildhall/service"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/utils"
)

func CreateGuildhallPostHandler(
	ctx context.Context,
	input *guildhalldto.CreateGuildhallPostInput,
) (*guildhalldto.CreateGuildhallPostOutput, error) {
	authorID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	post, err := guildhallsvc.NewGuildhallService().CreatePost(authorID, input.Body)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID),
			errors.Is(err, apperrors.ErrGuildhallUserNotFound):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInactiveUser):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPost):
			return nil, huma.Error400BadRequest(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to create Guildhall post")
		}
	}

	return &guildhalldto.CreateGuildhallPostOutput{
		Status: http.StatusCreated,
		Body:   *post,
	}, nil
}

func GetGuildhallPostHandler(
	ctx context.Context,
	input *guildhalldto.GetGuildhallPostInput,
) (*guildhalldto.GetGuildhallPostOutput, error) {
	viewerID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	post, err := guildhallsvc.NewGuildhallService().GetPost(input.PostID, viewerID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to load Guildhall post")
		}
	}

	return &guildhalldto.GetGuildhallPostOutput{Body: *post}, nil
}

func ListGuildhallPostsHandler(
	ctx context.Context,
	input *guildhalldto.ListGuildhallPostsInput,
) (*guildhalldto.ListGuildhallPostsOutput, error) {
	viewerID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	posts, err := guildhallsvc.NewGuildhallService().ListPosts(
		input.Type,
		input.Page,
		input.Limit,
		viewerID,
	)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPost):
			return nil, huma.Error400BadRequest(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to list Guildhall posts")
		}
	}

	return &guildhalldto.ListGuildhallPostsOutput{Body: *posts}, nil
}

func UpdateGuildhallPostHandler(
	ctx context.Context,
	input *guildhalldto.UpdateGuildhallPostInput,
) (*guildhalldto.UpdateGuildhallPostOutput, error) {
	authorID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	post, err := guildhallsvc.NewGuildhallService().UpdatePost(
		authorID,
		input.PostID,
		input.Body,
	)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID),
			errors.Is(err, apperrors.ErrGuildhallInvalidPost):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPoll):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPollOptionsLocked):
			return nil, huma.Error409Conflict(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotOwned):
			return nil, huma.Error403Forbidden(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to update Guildhall post")
		}
	}

	return &guildhalldto.UpdateGuildhallPostOutput{Body: *post}, nil
}

func DeleteGuildhallPostHandler(
	ctx context.Context,
	input *guildhalldto.DeleteGuildhallPostInput,
) (*guildhalldto.DeleteGuildhallPostOutput, error) {
	authorID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	err = guildhallsvc.NewGuildhallService().DeletePost(authorID, input.PostID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotOwned):
			return nil, huma.Error403Forbidden(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to delete Guildhall post")
		}
	}

	return &guildhalldto.DeleteGuildhallPostOutput{
		Body: guildhalldto.DeleteGuildhallPostResponse{
			Message: "Guildhall post deleted successfully",
		},
	}, nil
}

func CreateGuildhallCommentHandler(
	ctx context.Context,
	input *guildhalldto.CreateGuildhallCommentInput,
) (*guildhalldto.CreateGuildhallCommentOutput, error) {
	authorID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	comment, err := guildhallsvc.NewGuildhallService().CreateComment(authorID, input.PostID, input.Body)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID),
			errors.Is(err, apperrors.ErrGuildhallUserNotFound):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInactiveUser):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID),
			errors.Is(err, apperrors.ErrGuildhallInvalidComment):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to create Guildhall comment")
		}
	}

	return &guildhalldto.CreateGuildhallCommentOutput{
		Status: http.StatusCreated,
		Body:   *comment,
	}, nil
}

func ListGuildhallCommentsHandler(
	ctx context.Context,
	input *guildhalldto.ListGuildhallCommentsInput,
) (*guildhalldto.ListGuildhallCommentsOutput, error) {
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	comments, err := guildhallsvc.NewGuildhallService().ListComments(input.PostID, input.Page, input.Limit)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to list Guildhall comments")
		}
	}
	return &guildhalldto.ListGuildhallCommentsOutput{Body: *comments}, nil
}

func UpdateGuildhallCommentHandler(
	ctx context.Context,
	input *guildhalldto.UpdateGuildhallCommentInput,
) (*guildhalldto.UpdateGuildhallCommentOutput, error) {
	authorID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	comment, err := guildhallsvc.NewGuildhallService().UpdateComment(authorID, input.CommentID, input.Body)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidCommentID),
			errors.Is(err, apperrors.ErrGuildhallInvalidComment):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallCommentNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallCommentNotOwned):
			return nil, huma.Error403Forbidden(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to update Guildhall comment")
		}
	}
	return &guildhalldto.UpdateGuildhallCommentOutput{Body: *comment}, nil
}

func DeleteGuildhallCommentHandler(
	ctx context.Context,
	input *guildhalldto.DeleteGuildhallCommentInput,
) (*guildhalldto.DeleteGuildhallCommentOutput, error) {
	authorID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	err = guildhallsvc.NewGuildhallService().DeleteComment(authorID, input.CommentID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidCommentID):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallCommentNotFound):
			return nil, huma.Error404NotFound(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallCommentNotOwned):
			return nil, huma.Error403Forbidden(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to delete Guildhall comment")
		}
	}
	return &guildhalldto.DeleteGuildhallCommentOutput{
		Body: guildhalldto.DeleteGuildhallCommentResponse{Message: "Guildhall comment deleted successfully"},
	}, nil
}

func LikeGuildhallPostHandler(
	ctx context.Context,
	input *guildhalldto.LikeGuildhallPostInput,
) (*guildhalldto.LikeGuildhallPostOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	result, err := guildhallsvc.NewGuildhallService().LikePost(userID, input.PostID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID),
			errors.Is(err, apperrors.ErrGuildhallUserNotFound):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInactiveUser):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to like Guildhall post")
		}
	}
	return &guildhalldto.LikeGuildhallPostOutput{Body: *result}, nil
}

func UnlikeGuildhallPostHandler(
	ctx context.Context,
	input *guildhalldto.UnlikeGuildhallPostInput,
) (*guildhalldto.UnlikeGuildhallPostOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	result, err := guildhallsvc.NewGuildhallService().UnlikePost(userID, input.PostID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID),
			errors.Is(err, apperrors.ErrGuildhallUserNotFound):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInactiveUser):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to unlike Guildhall post")
		}
	}
	return &guildhalldto.UnlikeGuildhallPostOutput{Body: *result}, nil
}

func CastGuildhallVoteHandler(
	ctx context.Context,
	input *guildhalldto.CastGuildhallVoteInput,
) (*guildhalldto.CastGuildhallVoteOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	results, err := guildhallsvc.NewGuildhallService().CastPollVote(userID, input.PostID, input.Body)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID),
			errors.Is(err, apperrors.ErrGuildhallUserNotFound):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInactiveUser):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID),
			errors.Is(err, apperrors.ErrGuildhallInvalidPoll):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to cast Guildhall poll vote")
		}
	}
	return &guildhalldto.CastGuildhallVoteOutput{Body: *results}, nil
}

func GetGuildhallPollResultsHandler(
	ctx context.Context,
	input *guildhalldto.GetGuildhallPollResultsInput,
) (*guildhalldto.GetGuildhallPollResultsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized("user is not authenticated")
	}

	results, err := guildhallsvc.NewGuildhallService().GetPollResults(userID, input.PostID)
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrGuildhallInvalidUserID),
			errors.Is(err, apperrors.ErrGuildhallUserNotFound):
			return nil, huma.Error401Unauthorized(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInactiveUser),
			errors.Is(err, apperrors.ErrGuildhallPollNotVoted):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallInvalidPostID),
			errors.Is(err, apperrors.ErrGuildhallInvalidPoll):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.Is(err, apperrors.ErrGuildhallPostNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("failed to load Guildhall poll results")
		}
	}
	return &guildhalldto.GetGuildhallPollResultsOutput{Body: *results}, nil
}
