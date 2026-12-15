package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	authrepo "techguild-backend/modules/auth/repository"
	guildhalldto "techguild-backend/modules/guildhall/dto"
	guildhallrepo "techguild-backend/modules/guildhall/repository"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"techguild-backend/models"
)

var ()

type GuildhallService struct {
	postRepo     *guildhallrepo.GuildhallRepository
	commentRepo  *guildhallrepo.GuildhallCommentRepository
	reactionRepo *guildhallrepo.GuildhallReactionRepository
	voteRepo     *guildhallrepo.GuildhallVoteRepository
	userRepo     authrepo.UserRepository
}

func NewGuildhallService() *GuildhallService {
	return &GuildhallService{
		postRepo:     guildhallrepo.NewGuildhallRepository(),
		commentRepo:  guildhallrepo.NewGuildhallCommentRepository(),
		reactionRepo: guildhallrepo.NewGuildhallReactionRepository(),
		voteRepo:     guildhallrepo.NewGuildhallVoteRepository(),
		userRepo:     authrepo.NewUserRepository(),
	}
}

func (s *GuildhallService) CreatePost(
	authorID string,
	req guildhalldto.CreateGuildhallPostBody,
) (*guildhalldto.GuildhallPostResponse, error) {
	authorUUID, err := uuid.Parse(authorID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidUserID
	}

	author, err := s.userRepo.GetUserByID(authorID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if author == nil {
		return nil, apperrors.ErrGuildhallUserNotFound
	}
	if author.Status != models.StatusActive {
		return nil, apperrors.ErrGuildhallInactiveUser
	}

	content := strings.TrimSpace(req.Content)
	if content == "" {
		return nil, fmt.Errorf("%w: content is required", apperrors.ErrGuildhallInvalidPost)
	}

	title := strings.TrimSpace(req.Title)
	if len(title) > 200 {
		return nil, fmt.Errorf("%w: title must be at most 200 characters", apperrors.ErrGuildhallInvalidPost)
	}

	postType := models.GuildhallPostType(req.Type)
	switch postType {
	case models.GuildhallPostDiscussion,
		models.GuildhallPostQuestion,
		models.GuildhallPostProjectShowcase,
		models.GuildhallPostPoll,
		models.GuildhallPostOpportunity,
		models.GuildhallPostMedia:
	default:
		return nil, fmt.Errorf("%w: unsupported post type", apperrors.ErrGuildhallInvalidPost)
	}

	if postType == models.GuildhallPostPoll {
		if req.Details == nil {
			return nil, fmt.Errorf("%w: poll details are required", apperrors.ErrGuildhallInvalidPost)
		}

		options, ok := req.Details["options"].([]any)
		if !ok || len(options) < 2 {
			return nil, fmt.Errorf("%w: a poll requires at least two options", apperrors.ErrGuildhallInvalidPost)
		}

		seenOptions := make(map[string]struct{}, len(options))
		for _, value := range options {
			option, ok := value.(string)
			if !ok || strings.TrimSpace(option) == "" {
				return nil, fmt.Errorf("%w: poll options must be non-empty strings", apperrors.ErrGuildhallInvalidPost)
			}

			normalizedOption := strings.ToLower(strings.TrimSpace(option))
			if _, exists := seenOptions[normalizedOption]; exists {
				return nil, fmt.Errorf("%w: poll options must be unique", apperrors.ErrGuildhallInvalidPost)
			}
			seenOptions[normalizedOption] = struct{}{}
		}
	}

	linkURL := strings.TrimSpace(req.LinkURL)
	if len(linkURL) > 2048 {
		return nil, fmt.Errorf("%w: link_url must be at most 2048 characters", apperrors.ErrGuildhallInvalidPost)
	}
	if linkURL != "" {
		parsedURL, err := url.ParseRequestURI(linkURL)
		if err != nil ||
			(parsedURL.Scheme != "http" && parsedURL.Scheme != "https") ||
			parsedURL.Host == "" {
			return nil, fmt.Errorf("%w: link_url must be an absolute HTTP or HTTPS URL", apperrors.ErrGuildhallInvalidPost)
		}
	}

	var detailsJSON []byte
	if req.Details != nil {
		detailsJSON, err = json.Marshal(req.Details)
		if err != nil {
			return nil, fmt.Errorf("%w: details must be valid JSON", apperrors.ErrGuildhallInvalidPost)
		}
		if len(detailsJSON) > 32*1024 {
			return nil, fmt.Errorf("%w: details must not exceed 32 KB", apperrors.ErrGuildhallInvalidPost)
		}
	}

	post := models.GuildhallPost{
		AuthorID: authorUUID,
		Type:     postType,
		Title:    title,
		Content:  content,
		LinkURL:  linkURL,
		Details:  detailsJSON,
	}

	if err := s.postRepo.CreatePost(&post); err != nil {
		return nil, err
	}

	var responseDetails map[string]any
	if len(post.Details) > 0 {
		if err := json.Unmarshal(post.Details, &responseDetails); err != nil {
			return nil, fmt.Errorf("decode Guildhall post details: %w", err)
		}
	}

	return &guildhalldto.GuildhallPostResponse{
		ID:        post.ID.String(),
		Type:      string(post.Type),
		Title:     post.Title,
		Content:   post.Content,
		LinkURL:   post.LinkURL,
		Details:   responseDetails,
		AuthorID:  post.AuthorID.String(),
		CreatedAt: post.CreatedAt,
	}, nil
}

func (s *GuildhallService) GetPost(postID, viewerID string) (*guildhalldto.GuildhallPostResponse, error) {
	postUUID, err := uuid.Parse(postID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidPostID
	}
	viewerUUID, err := uuid.Parse(viewerID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidUserID
	}

	post, err := s.postRepo.FindPostByID(postUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	}
	if err != nil {
		return nil, err
	}

	summaries, err := s.reactionRepo.Summaries([]uuid.UUID{postUUID}, viewerUUID)
	if err != nil {
		return nil, err
	}
	return buildGuildhallPostResponse(post, summaries[postUUID])
}

func (s *GuildhallService) ListPosts(
	postType string,
	page int,
	limit int,
	viewerID string,
) (*guildhalldto.ListGuildhallPostsResponse, error) {
	viewerUUID, err := uuid.Parse(viewerID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidUserID
	}

	if postType != "" {
		switch models.GuildhallPostType(postType) {
		case models.GuildhallPostDiscussion,
			models.GuildhallPostQuestion,
			models.GuildhallPostProjectShowcase,
			models.GuildhallPostPoll,
			models.GuildhallPostOpportunity,
			models.GuildhallPostMedia:
		default:
			return nil, fmt.Errorf("%w: unsupported post type", apperrors.ErrGuildhallInvalidPost)
		}
	}

	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	offset := (page - 1) * limit
	posts, total, err := s.postRepo.ListPosts(postType, offset, limit)
	if err != nil {
		return nil, err
	}
	postIDs := make([]uuid.UUID, 0, len(posts))
	for _, post := range posts {
		postIDs = append(postIDs, post.ID)
	}
	summaries, err := s.reactionRepo.Summaries(postIDs, viewerUUID)
	if err != nil {
		return nil, err
	}

	response := &guildhalldto.ListGuildhallPostsResponse{
		Posts: make([]guildhalldto.GuildhallPostResponse, 0, len(posts)),
		Total: total,
		Page:  page,
		Limit: limit,
	}

	for _, post := range posts {
		postResponse, err := buildGuildhallPostResponse(&post, summaries[post.ID])
		if err != nil {
			return nil, err
		}
		response.Posts = append(response.Posts, *postResponse)
	}

	return response, nil
}

func (s *GuildhallService) UpdatePost(
	authorID string,
	postID string,
	req guildhalldto.UpdateGuildhallPostBody,
) (*guildhalldto.GuildhallPostResponse, error) {
	authorUUID, err := uuid.Parse(authorID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidUserID
	}

	postUUID, err := uuid.Parse(postID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidPostID
	}

	post, err := s.postRepo.FindPostByID(postUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	}
	if err != nil {
		return nil, err
	}

	if post.AuthorID != authorUUID {
		return nil, apperrors.ErrGuildhallPostNotOwned
	}

	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if len(title) > 200 {
			return nil, fmt.Errorf("%w: title must be at most 200 characters", apperrors.ErrGuildhallInvalidPost)
		}
		post.Title = title
	}

	if req.Content != nil {
		content := strings.TrimSpace(*req.Content)
		if content == "" {
			return nil, fmt.Errorf("%w: content cannot be empty", apperrors.ErrGuildhallInvalidPost)
		}
		post.Content = content
	}

	if req.LinkURL != nil {
		linkURL := strings.TrimSpace(*req.LinkURL)
		if len(linkURL) > 2048 {
			return nil, fmt.Errorf("%w: link_url must be at most 2048 characters", apperrors.ErrGuildhallInvalidPost)
		}
		if linkURL != "" {
			parsedURL, err := url.ParseRequestURI(linkURL)
			if err != nil ||
				(parsedURL.Scheme != "http" && parsedURL.Scheme != "https") ||
				parsedURL.Host == "" {
				return nil, fmt.Errorf("%w: link_url must be an absolute HTTP or HTTPS URL", apperrors.ErrGuildhallInvalidPost)
			}
		}
		post.LinkURL = linkURL
	}

	optionsChanged := false
	if req.Details != nil {
		if post.Type == models.GuildhallPostPoll {
			newOptions, err := guildhallPollOptionsFromMap(*req.Details)
			if err != nil {
				return nil, err
			}
			currentOptions, err := guildhallPollOptions(post.Details)
			if err != nil {
				return nil, err
			}
			optionsChanged = !sameGuildhallPollOptions(currentOptions, newOptions)
		}

		detailsJSON, err := json.Marshal(*req.Details)
		if err != nil {
			return nil, fmt.Errorf("%w: details must be valid JSON", apperrors.ErrGuildhallInvalidPost)
		}
		if len(detailsJSON) > 32*1024 {
			return nil, fmt.Errorf("%w: details must not exceed 32 KB", apperrors.ErrGuildhallInvalidPost)
		}
		post.Details = detailsJSON
	}

	// GUILD-101: the vote check and the write are one unit. The post row is
	// locked (SELECT ... FOR UPDATE) and, when the options change, the "no votes
	// yet" guard rides along in the UPDATE's WHERE clause — a vote landing
	// between the read and the write can never be orphaned.
	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		var locked models.GuildhallPost
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, "id = ?", postUUID).Error; err != nil {
			return err
		}

		query := tx.Model(&models.GuildhallPost{}).
			Where("id = ? AND author_id = ?", post.ID, post.AuthorID)
		if optionsChanged {
			query = query.Where(
				"NOT EXISTS (SELECT 1 FROM guildhall_votes WHERE guildhall_votes.post_id = guildhall_posts.id)")
		}

		result := query.Updates(map[string]interface{}{
			"title":    post.Title,
			"content":  post.Content,
			"link_url": post.LinkURL,
			"details":  post.Details,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if optionsChanged {
				var votes int64
				if err := tx.Model(&models.GuildhallVote{}).
					Where("post_id = ?", postUUID).
					Count(&votes).Error; err != nil {
					return err
				}
				if votes > 0 {
					return apperrors.ErrGuildhallPollOptionsLocked
				}
			}
			return gorm.ErrRecordNotFound
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	}
	if err != nil {
		return nil, err
	}

	summaries, err := s.reactionRepo.Summaries([]uuid.UUID{postUUID}, authorUUID)
	if err != nil {
		return nil, err
	}
	return buildGuildhallPostResponse(post, summaries[postUUID])
}

func (s *GuildhallService) DeletePost(authorID, postID string) error {
	authorUUID, err := uuid.Parse(authorID)
	if err != nil {
		return apperrors.ErrGuildhallInvalidUserID
	}

	postUUID, err := uuid.Parse(postID)
	if err != nil {
		return apperrors.ErrGuildhallInvalidPostID
	}

	post, err := s.postRepo.FindPostByID(postUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrGuildhallPostNotFound
	}
	if err != nil {
		return err
	}

	if post.AuthorID != authorUUID {
		return apperrors.ErrGuildhallPostNotOwned
	}

	if err := s.postRepo.DeletePost(postUUID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrGuildhallPostNotFound
		}
		return err
	}

	return nil
}

func (s *GuildhallService) CreateComment(
	authorID string,
	postID string,
	req guildhalldto.CreateGuildhallCommentBody,
) (*guildhalldto.GuildhallCommentResponse, error) {
	authorUUID, err := uuid.Parse(authorID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidUserID
	}
	postUUID, err := uuid.Parse(postID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidPostID
	}

	author, err := s.userRepo.GetUserByID(authorID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if author == nil {
		return nil, apperrors.ErrGuildhallUserNotFound
	}
	if author.Status != models.StatusActive {
		return nil, apperrors.ErrGuildhallInactiveUser
	}

	if _, err := s.postRepo.FindPostByID(postUUID); errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	} else if err != nil {
		return nil, err
	}

	content, err := validateGuildhallCommentContent(req.Content)
	if err != nil {
		return nil, err
	}

	comment := models.GuildhallComment{
		PostID:   postUUID,
		AuthorID: authorUUID,
		Content:  content,
	}
	if err := s.commentRepo.Create(&comment); err != nil {
		return nil, err
	}

	return guildhallCommentResponse(&comment), nil
}

func (s *GuildhallService) ListComments(
	postID string,
	page int,
	limit int,
) (*guildhalldto.ListGuildhallCommentsResponse, error) {
	postUUID, err := uuid.Parse(postID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidPostID
	}
	if _, err := s.postRepo.FindPostByID(postUUID); errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	} else if err != nil {
		return nil, err
	}

	page, limit = normalizeGuildhallPagination(page, limit)
	comments, total, err := s.commentRepo.ListByPostID(postUUID, (page-1)*limit, limit)
	if err != nil {
		return nil, err
	}

	response := &guildhalldto.ListGuildhallCommentsResponse{
		Comments: make([]guildhalldto.GuildhallCommentResponse, 0, len(comments)),
		Total:    total,
		Page:     page,
		Limit:    limit,
	}
	for i := range comments {
		response.Comments = append(response.Comments, *guildhallCommentResponse(&comments[i]))
	}
	return response, nil
}

func (s *GuildhallService) UpdateComment(
	authorID string,
	commentID string,
	req guildhalldto.UpdateGuildhallCommentBody,
) (*guildhalldto.GuildhallCommentResponse, error) {
	authorUUID, err := uuid.Parse(authorID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidUserID
	}
	commentUUID, err := uuid.Parse(commentID)
	if err != nil {
		return nil, apperrors.ErrGuildhallInvalidCommentID
	}

	comment, err := s.commentRepo.FindByID(commentUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallCommentNotFound
	}
	if err != nil {
		return nil, err
	}
	if comment.AuthorID != authorUUID {
		return nil, apperrors.ErrGuildhallCommentNotOwned
	}

	comment.Content, err = validateGuildhallCommentContent(req.Content)
	if err != nil {
		return nil, err
	}
	if err := s.commentRepo.Update(comment); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrGuildhallCommentNotFound
		}
		return nil, err
	}
	return guildhallCommentResponse(comment), nil
}

func (s *GuildhallService) DeleteComment(authorID, commentID string) error {
	authorUUID, err := uuid.Parse(authorID)
	if err != nil {
		return apperrors.ErrGuildhallInvalidUserID
	}
	commentUUID, err := uuid.Parse(commentID)
	if err != nil {
		return apperrors.ErrGuildhallInvalidCommentID
	}

	comment, err := s.commentRepo.FindByID(commentUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrGuildhallCommentNotFound
	}
	if err != nil {
		return err
	}
	if comment.AuthorID != authorUUID {
		return apperrors.ErrGuildhallCommentNotOwned
	}
	if err := s.commentRepo.Delete(commentUUID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrGuildhallCommentNotFound
		}
		return err
	}
	return nil
}

func validateGuildhallCommentContent(content string) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return "", fmt.Errorf("%w: content is required", apperrors.ErrGuildhallInvalidComment)
	}
	if len([]rune(content)) > 5000 {
		return "", fmt.Errorf("%w: content must be at most 5000 characters", apperrors.ErrGuildhallInvalidComment)
	}
	return content, nil
}

func guildhallCommentResponse(comment *models.GuildhallComment) *guildhalldto.GuildhallCommentResponse {
	return &guildhalldto.GuildhallCommentResponse{
		ID:        comment.ID.String(),
		PostID:    comment.PostID.String(),
		AuthorID:  comment.AuthorID.String(),
		Content:   comment.Content,
		CreatedAt: comment.CreatedAt,
		UpdatedAt: comment.UpdatedAt,
	}
}

func normalizeGuildhallPagination(page, limit int) (int, int) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return page, limit
}

func buildGuildhallPostResponse(
	post *models.GuildhallPost,
	reactionSummary guildhallrepo.GuildhallReactionSummary,
) (*guildhalldto.GuildhallPostResponse, error) {
	var details map[string]any
	if len(post.Details) > 0 {
		if err := json.Unmarshal(post.Details, &details); err != nil {
			return nil, fmt.Errorf("decode Guildhall post details: %w", err)
		}
	}

	return &guildhalldto.GuildhallPostResponse{
		ID:        post.ID.String(),
		Type:      string(post.Type),
		Title:     post.Title,
		Content:   post.Content,
		LinkURL:   post.LinkURL,
		Details:   details,
		AuthorID:  post.AuthorID.String(),
		LikeCount: reactionSummary.LikeCount,
		LikedByMe: reactionSummary.LikedByMe,
		CreatedAt: post.CreatedAt,
	}, nil
}

func (s *GuildhallService) LikePost(userID, postID string) (*guildhalldto.GuildhallLikeResponse, error) {
	userUUID, postUUID, err := s.parseReactionIDs(userID, postID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureActiveUser(userID); err != nil {
		return nil, err
	}
	if _, err := s.postRepo.FindPostByID(postUUID); errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	} else if err != nil {
		return nil, err
	}
	if err := s.reactionRepo.Like(postUUID, userUUID); err != nil {
		return nil, err
	}
	return s.guildhallLikeResponse(postUUID, userUUID)
}

func (s *GuildhallService) UnlikePost(userID, postID string) (*guildhalldto.GuildhallLikeResponse, error) {
	userUUID, postUUID, err := s.parseReactionIDs(userID, postID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureActiveUser(userID); err != nil {
		return nil, err
	}
	if _, err := s.postRepo.FindPostByID(postUUID); errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	} else if err != nil {
		return nil, err
	}
	if err := s.reactionRepo.Unlike(postUUID, userUUID); err != nil {
		return nil, err
	}
	return s.guildhallLikeResponse(postUUID, userUUID)
}

func (s *GuildhallService) parseReactionIDs(userID, postID string) (uuid.UUID, uuid.UUID, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, uuid.Nil, apperrors.ErrGuildhallInvalidUserID
	}
	postUUID, err := uuid.Parse(postID)
	if err != nil {
		return uuid.Nil, uuid.Nil, apperrors.ErrGuildhallInvalidPostID
	}
	return userUUID, postUUID, nil
}

func (s *GuildhallService) ensureActiveUser(userID string) error {
	user, err := s.userRepo.GetUserByID(userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrGuildhallUserNotFound
	}
	if err != nil {
		return err
	}
	if user == nil {
		return apperrors.ErrGuildhallUserNotFound
	}
	if user.Status != models.StatusActive {
		return apperrors.ErrGuildhallInactiveUser
	}
	return nil
}

func (s *GuildhallService) guildhallLikeResponse(
	postID uuid.UUID,
	userID uuid.UUID,
) (*guildhalldto.GuildhallLikeResponse, error) {
	summaries, err := s.reactionRepo.Summaries([]uuid.UUID{postID}, userID)
	if err != nil {
		return nil, err
	}
	summary := summaries[postID]
	return &guildhalldto.GuildhallLikeResponse{
		PostID:    postID.String(),
		Liked:     summary.LikedByMe,
		LikeCount: summary.LikeCount,
	}, nil
}

func (s *GuildhallService) CastPollVote(
	userID string,
	postID string,
	req guildhalldto.CastGuildhallVoteBody,
) (*guildhalldto.GuildhallPollResultsResponse, error) {
	userUUID, postUUID, err := s.parseReactionIDs(userID, postID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureActiveUser(userID); err != nil {
		return nil, err
	}

	// GUILD-101: lock the post row and read + validate + write in one unit, so
	// a concurrent options edit can never accept a vote for an option that no
	// longer exists (and return the existing invalid-option error when it does).
	var post *models.GuildhallPost
	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		var locked models.GuildhallPost
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, "id = ?", postUUID).Error; err != nil {
			return err
		}
		if locked.Type != models.GuildhallPostPoll {
			return apperrors.ErrGuildhallInvalidPoll
		}

		options, err := guildhallPollOptions(locked.Details)
		if err != nil {
			return err
		}
		selectedOption, err := findGuildhallPollOption(options, req.Option)
		if err != nil {
			return err
		}

		vote := models.GuildhallVote{
			PostID: postUUID,
			UserID: userUUID,
			Option: selectedOption,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "post_id"},
				{Name: "user_id"},
			},
			DoUpdates: clause.AssignmentColumns([]string{"option", "updated_at"}),
		}).Create(&vote).Error; err != nil {
			return err
		}

		post = &locked
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	}
	if err != nil {
		return nil, err
	}

	return s.guildhallPollResults(post, userUUID)
}

func (s *GuildhallService) GetPollResults(
	userID string,
	postID string,
) (*guildhalldto.GuildhallPollResultsResponse, error) {
	userUUID, postUUID, err := s.parseReactionIDs(userID, postID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureActiveUser(userID); err != nil {
		return nil, err
	}

	post, err := s.postRepo.FindPostByID(postUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrGuildhallPostNotFound
	}
	if err != nil {
		return nil, err
	}
	if post.Type != models.GuildhallPostPoll {
		return nil, apperrors.ErrGuildhallInvalidPoll
	}

	hasVoted, err := s.voteRepo.HasUserVoted(postUUID, userUUID)
	if err != nil {
		return nil, err
	}
	if !hasVoted {
		return nil, apperrors.ErrGuildhallPollNotVoted
	}

	return s.guildhallPollResults(post, userUUID)
}

func (s *GuildhallService) guildhallPollResults(
	post *models.GuildhallPost,
	userID uuid.UUID,
) (*guildhalldto.GuildhallPollResultsResponse, error) {
	options, err := guildhallPollOptions(post.Details)
	if err != nil {
		return nil, err
	}
	voteCounts, totalVotes, err := s.voteRepo.Counts(post.ID)
	if err != nil {
		return nil, err
	}
	userVote, err := s.voteRepo.UserOption(post.ID, userID)
	if err != nil {
		return nil, err
	}

	countsByOption := make(map[string]int64, len(voteCounts))
	for _, count := range voteCounts {
		countsByOption[normalizeGuildhallPollOption(count.Option)] = count.Votes
	}

	response := &guildhalldto.GuildhallPollResultsResponse{
		PostID:     post.ID.String(),
		TotalVotes: totalVotes,
		UserVote:   userVote,
		Options:    make([]guildhalldto.GuildhallPollOptionResult, 0, len(options)),
	}
	for _, option := range options {
		count := countsByOption[normalizeGuildhallPollOption(option)]
		percentage := 0.0
		if totalVotes > 0 {
			percentage = math.Round(float64(count)*10000/float64(totalVotes)) / 100
		}
		response.Options = append(response.Options, guildhalldto.GuildhallPollOptionResult{
			Option:     option,
			Votes:      count,
			Percentage: percentage,
		})
	}
	return response, nil
}

func guildhallPollOptions(details []byte) ([]string, error) {
	var detailsMap map[string]any
	if err := json.Unmarshal(details, &detailsMap); err != nil {
		return nil, fmt.Errorf("%w: poll details are invalid", apperrors.ErrGuildhallInvalidPoll)
	}
	return guildhallPollOptionsFromMap(detailsMap)
}

func guildhallPollOptionsFromMap(details map[string]any) ([]string, error) {
	rawOptions, ok := details["options"].([]any)
	if !ok || len(rawOptions) < 2 {
		return nil, fmt.Errorf("%w: a poll requires at least two options", apperrors.ErrGuildhallInvalidPoll)
	}

	options := make([]string, 0, len(rawOptions))
	seen := make(map[string]struct{}, len(rawOptions))
	for _, rawOption := range rawOptions {
		option, ok := rawOption.(string)
		option = strings.TrimSpace(option)
		if !ok || option == "" {
			return nil, fmt.Errorf("%w: poll options must be non-empty strings", apperrors.ErrGuildhallInvalidPoll)
		}
		key := normalizeGuildhallPollOption(option)
		if _, exists := seen[key]; exists {
			return nil, fmt.Errorf("%w: poll options must be unique", apperrors.ErrGuildhallInvalidPoll)
		}
		seen[key] = struct{}{}
		options = append(options, option)
	}
	return options, nil
}

func findGuildhallPollOption(options []string, selected string) (string, error) {
	selected = strings.TrimSpace(selected)
	if selected == "" {
		return "", fmt.Errorf("%w: option is required", apperrors.ErrGuildhallInvalidPoll)
	}
	selectedKey := normalizeGuildhallPollOption(selected)
	for _, option := range options {
		if normalizeGuildhallPollOption(option) == selectedKey {
			return option, nil
		}
	}
	return "", fmt.Errorf("%w: selected option does not exist", apperrors.ErrGuildhallInvalidPoll)
}

func normalizeGuildhallPollOption(option string) string {
	return strings.ToLower(strings.TrimSpace(option))
}

func sameGuildhallPollOptions(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	leftOptions := make(map[string]int, len(left))
	for _, option := range left {
		leftOptions[normalizeGuildhallPollOption(option)]++
	}
	for _, option := range right {
		key := normalizeGuildhallPollOption(option)
		if leftOptions[key] == 0 {
			return false
		}
		leftOptions[key]--
	}
	return true
}
