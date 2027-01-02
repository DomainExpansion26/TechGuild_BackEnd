package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"techguild-backend/apperrors"
	kycdto "techguild-backend/modules/kyc/dto"
	kycrepo "techguild-backend/modules/kyc/repository"
	kycsvc "techguild-backend/modules/kyc/service"
	"time"

	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"
)

type VerificationController struct {
	service    *kycsvc.VerificationService
	ipResolver *utils.IPResolver
}

func NewVerificationController(service *kycsvc.VerificationService) *VerificationController {
	return &VerificationController{service: service}
}

// SetIPResolver attaches the shared client-IP resolver (wired from main.go).
func (c *VerificationController) SetIPResolver(r *utils.IPResolver) {
	c.ipResolver = r
}

func (c *VerificationController) resolveClientIP(
	remoteAddr string,
	forwardedFor string,
) (netip.Addr, error) {
	if c.ipResolver == nil {
		return netip.Addr{}, errors.New("IP resolver is not configured")
	}

	return c.ipResolver.Resolve(remoteAddr, forwardedFor)
}

// Helper to map service errors to Huma HTTP errors
func mapVerificationError(err error) error {
	if err == nil {
		return nil
	}

	// Map specific business logic errors to 409 Conflict
	if errors.Is(err, apperrors.ErrDuplicateGovtID) || errors.Is(err, apperrors.ErrDuplicatePAN) {
		return huma.Error409Conflict(err.Error())
	}

	// Map ML queue/Redis outage to 503 Service Unavailable.
	if errors.Is(err, apperrors.ErrMLQueueFailed) {
		return huma.Error503ServiceUnavailable("Verification service is temporarily unavailable. Please try again shortly.")
	}

	// Map state errors to 400 Bad Request
	if errors.Is(err, apperrors.ErrAlreadySubmitted) || errors.Is(err, apperrors.ErrInvalidState) {
		return huma.Error400BadRequest(err.Error())
	}

	// Document type must match the account type (individual vs business).
	if errors.Is(err, apperrors.ErrInvalidDocTypeForAccount) {
		return huma.Error400BadRequest("This document type is not allowed for your account type")
	}

	var rlErr *kycrepo.RateLimitError
	if errors.As(err, &rlErr) {
		seconds := int(math.Ceil(rlErr.RetryAfter.Seconds()))
		if seconds < 1 {
			seconds = 1
		}

		responseErr := huma.Error429TooManyRequests(
			fmt.Sprintf("rate limited (%s); retry after %ds", rlErr.Scope, seconds),
		)

		return huma.ErrorWithHeaders(responseErr, http.Header{
			"Retry-After": []string{strconv.Itoa(seconds)},
		})
	}

	// Default to 400 for business logic validation
	return huma.Error400BadRequest(err.Error())
}

// ==========================================
// 1. User: Info Updates
// ==========================================

func (c *VerificationController) UpdateIndividualInfoHandler(ctx context.Context, input *kycdto.UpdateIndividualInfoInput) (*kycdto.UpdateIndividualInfoOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	clientIP, err := c.resolveClientIP(input.RemoteAddr, input.ForwardedFor)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid client address")
	}

	if err := c.service.UpdateIndividualInfoRateLimited(
		ctx,
		userID,
		input.Body,
		clientIP,
		input.UserAgent,
	); err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.UpdateIndividualInfoOutput{
		Body: kycdto.VerificationMessageResponse{Message: "Individual info saved to draft"},
	}, nil
}

func (c *VerificationController) UpdateBusinessInfoHandler(ctx context.Context, input *kycdto.UpdateBusinessInfoInput) (*kycdto.UpdateBusinessInfoOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	clientIP, err := c.resolveClientIP(input.RemoteAddr, input.ForwardedFor)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid client address")
	}

	if err := c.service.UpdateBusinessInfoRateLimited(
		ctx,
		userID,
		input.Body,
		clientIP,
		input.UserAgent,
	); err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.UpdateBusinessInfoOutput{
		Body: kycdto.VerificationMessageResponse{Message: "Business info saved to draft"},
	}, nil
}

func (c *VerificationController) UpdateBankDetailsHandler(ctx context.Context, input *kycdto.UpdateBankDetailsInput) (*kycdto.UpdateBankDetailsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	clientIP, err := c.resolveClientIP(input.RemoteAddr, input.ForwardedFor)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid client address")
	}

	if err := c.service.UpdateBankDetailsRateLimited(
		ctx,
		userID,
		input.Body,
		clientIP,
		input.UserAgent,
	); err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.UpdateBankDetailsOutput{
		Body: kycdto.VerificationMessageResponse{Message: "Bank details securely saved"},
	}, nil
}

// ==========================================
// 2. User: Upload Document (Multipart)
// ==========================================

func (c *VerificationController) UploadDocumentHandler(ctx context.Context, input *kycdto.UploadDocumentInput) (*kycdto.UploadDocumentOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()

	// ✅ FIXED: form.File implements multipart.File. Pass it directly with filename.
	clientIP, err := c.resolveClientIP(input.RemoteAddr, input.ForwardedFor)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid client address")
	}

	res, err := c.service.UploadDocumentRateLimited(
		ctx,
		userID,
		form.DocumentType,
		form.File,
		form.File.Filename,
		clientIP,
		input.UserAgent,
	)
	if err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.UploadDocumentOutput{Body: *res}, nil
}

// ==========================================
// 3. User: Submit & Status
// ==========================================

func (c *VerificationController) SubmitVerificationHandler(ctx context.Context, input *kycdto.SubmitVerificationInput) (*kycdto.SubmitVerificationOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	// Resolve the true client IP (honours X-Forwarded-For only when the peer
	// is a configured trusted proxy) and capture the User-Agent for the
	// attempt audit trail.
	clientIP, err := c.resolveClientIP(input.ClientAddrResolver.RemoteAddr, input.ForwardedFor)
	if err != nil {
		return nil, huma.Error400BadRequest("invalid client address")
	}
	userAgent := input.UserAgent

	if err := c.service.SubmitVerification(ctx, userID, clientIP, userAgent); err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.SubmitVerificationOutput{
		Body: kycdto.VerificationMessageResponse{Message: "Verification submitted successfully. Pending review."},
	}, nil
}

func (c *VerificationController) GetStatusHandler(ctx context.Context, input *kycdto.GetVerificationStatusInput) (*kycdto.GetVerificationStatusOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	status, err := c.service.GetStatus(userID)
	if err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.GetVerificationStatusOutput{Body: *status}, nil
}

// ==========================================
// 4. Admin Flow
// ==========================================

func (c *VerificationController) AdminGetQueueHandler(ctx context.Context, input *kycdto.GetAdminPendingListInput) (*kycdto.GetAdminPendingListOutput, error) {
	page := input.Page
	limit := input.Limit

	if page < 1 {
		page = 1
	}

	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	offset := (page - 1) * limit

	items, total, err := c.service.AdminGetQueue(limit, offset)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &kycdto.GetAdminPendingListOutput{
		Body: kycdto.AdminVerificationListResponse{
			Items: items,
			Pagination: kycdto.QueuePaginationMeta{
				Limit:   limit,
				Offset:  offset,
				Total:   total,
				HasMore: int64(offset+limit) < total,
			},
		},
	}, nil
}

func (c *VerificationController) AdminReviewHandler(ctx context.Context, input *kycdto.AdminReviewInput) (*kycdto.AdminReviewOutput, error) {
	// adminID extraction (agar future mein audit log ke liye chahiye)
	adminID, _ := utils.GetUserIDFromHumaContext(ctx)

	if err := c.service.AdminReview(adminID, input.ID, input.Body); err != nil {
		return nil, mapVerificationError(err)
	}

	return &kycdto.AdminReviewOutput{
		Body: kycdto.VerificationMessageResponse{Message: "Verification reviewed successfully"},
	}, nil
}

// ==========================================
// 5. Admin Flow: KYC AI Pipeline (Phase D)
// ==========================================

const (
	adminQueueDefaultLimit = 20
	adminQueueMaxLimit     = 100
)

// mapAdminPipelineError maps the AI-pipeline service errors to Huma errors.
// Business-rule violations -> 400, missing records -> 404, everything else
// (DB/network failures) -> 500 so it surfaces as a server problem, not a
// client payload problem.
func mapAdminPipelineError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, apperrors.ErrInvalidAdminAction) {
		return huma.Error400BadRequest(err.Error())
	}
	if errors.Is(err, apperrors.ErrMLQueueFailed) {
		return huma.Error503ServiceUnavailable(err.Error())
	}
	if strings.Contains(err.Error(), "not found") {
		return huma.Error404NotFound(err.Error())
	}
	return huma.Error500InternalServerError(err.Error())
}

// clampQueueParams normalizes admin pagination inputs.
func clampQueueParams(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = adminQueueDefaultLimit
	}
	if limit > adminQueueMaxLimit {
		limit = adminQueueMaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// queuePaginationFrom computes the pagination envelope.
func queuePaginationFrom(limit, offset int, total int64) kycdto.QueuePaginationMeta {
	return kycdto.QueuePaginationMeta{
		Limit:   limit,
		Offset:  offset,
		Total:   total,
		HasMore: int64(offset+limit) < total,
	}
}

// unmarshalJSONB safely decodes an optional JSONB blob into a generic map.
func unmarshalJSONB(blob []byte) map[string]interface{} {
	if len(blob) == 0 {
		return nil
	}
	var m map[string]interface{}
	if err := json.Unmarshal(blob, &m); err != nil {
		return nil
	}
	return m
}

// extractJSONFloat pulls the first present numeric key (number or numeric
// string) from a vendor result map. Keys have fallbacks because vendor payload
// shapes vary slightly between runs/models.
func extractJSONFloat(m map[string]interface{}, keys ...string) *float64 {
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		switch f := v.(type) {
		case float64:
			return &f
		case string:
			if parsed, err := strconv.ParseFloat(f, 64); err == nil {
				return &parsed
			}
		}
	}
	return nil
}

// extractJSONString pulls the first present string key.
func extractJSONString(m map[string]interface{}, keys ...string) *string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return &s
		}
	}
	return nil
}

func extractJSONBool(m map[string]interface{}, keys ...string) *bool {
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		switch b := v.(type) {
		case bool:
			return &b
		case string:
			if parsed, err := strconv.ParseBool(b); err == nil {
				return &parsed
			}
		}
	}
	return nil
}

// nestedJSONMap walks nested JSON objects, returning nil on any non-object.
func nestedJSONMap(m map[string]interface{}, keys ...string) map[string]interface{} {
	current := m
	for _, k := range keys {
		if current == nil {
			return nil
		}
		next, ok := current[k].(map[string]interface{})
		if !ok {
			return nil
		}
		current = next
	}
	return current
}

func extractJSONStringSlice(m map[string]interface{}, key string) []string {
	raw, ok := m[key].([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseAIScores converts the JSONB result columns into the DTO. Returns nil if
// none of the blobs contained any usable data.
func parseAIScores(rec *models.VerificationRecord) *kycdto.VerificationAIScores {
	scores := &kycdto.VerificationAIScores{}
	populated := false

	if face := unmarshalJSONB(rec.FaceMatchResult); face != nil {
		if v := extractJSONFloat(face, "face_similarity", "similarity", "face_match_score"); v != nil {
			scores.FaceSimilarity = v
			populated = true
		}
		docComparison := nestedJSONMap(face, "document_in_selfie", "comparison")
		if v := extractJSONString(face, "document_in_selfie_decision"); v != nil {
			scores.DocumentInSelfieDecision = v
			populated = true
		} else if v := extractJSONString(docComparison, "decision"); v != nil {
			scores.DocumentInSelfieDecision = v
			populated = true
		}
		if v := extractJSONFloat(face, "document_in_selfie_score"); v != nil {
			scores.DocumentInSelfieScore = v
			populated = true
		} else if v := extractJSONFloat(docComparison, "score"); v != nil {
			scores.DocumentInSelfieScore = v
			populated = true
		}
		if v := extractJSONBool(face, "document_in_selfie_match"); v != nil {
			scores.DocumentInSelfieMatch = v
			populated = true
		}

		business := nestedJSONMap(face, "business_docs")
		if v := extractJSONString(face, "business_decision", "business_docs_decision"); v != nil {
			scores.BusinessDecision = v
			populated = true
		} else if v := extractJSONString(business, "decision"); v != nil {
			scores.BusinessDecision = v
			populated = true
		}
		if v := extractJSONFloat(face, "business_docs_score"); v != nil {
			scores.BusinessDocsScore = v
			populated = true
		} else if v := extractJSONFloat(business, "score"); v != nil {
			scores.BusinessDocsScore = v
			populated = true
		}
		if v := extractJSONString(business, "reason"); v != nil {
			scores.BusinessDocsReason = v
			populated = true
		}
		if v := extractJSONStringSlice(business, "signals"); v != nil {
			scores.BusinessDocsSignals = v
			populated = true
		}
	}
	if live := unmarshalJSONB(rec.LivenessResult); live != nil {
		if v := extractJSONFloat(live, "liveness_score", "score"); v != nil {
			scores.LivenessScore = v
			populated = true
		}
	}
	if ocr := unmarshalJSONB(rec.OCROcrResult); ocr != nil {
		if v := extractJSONFloat(ocr, "ocr_confidence", "confidence", "score"); v != nil {
			scores.OCRConfidence = v
			populated = true
		}
		if v := extractJSONString(ocr, "ocr_name", "full_name", "name"); v != nil {
			scores.OCRName = v
			populated = true
		}
		if v := extractJSONString(ocr, "ocr_dob", "date_of_birth", "dob"); v != nil {
			scores.OCRDOB = v
			populated = true
		}
	}

	if !populated {
		return nil
	}
	return scores
}

// buildDocRefs maps stored documents to url/type refs for admin rendering.
func buildDocRefs(docs []models.VerificationDocument) []kycdto.VerificationDocRef {
	refs := make([]kycdto.VerificationDocRef, 0, len(docs))
	for _, d := range docs {
		refs = append(refs, kycdto.VerificationDocRef{Type: d.DocumentType, URL: d.FileURL})
	}
	return refs
}

// buildVerificationQueueItem assembles a queue row: identity + pipeline state
// + parsed AI scores + document URLs. Documents are passed in by the handler
// (fetched via the service, since queue queries preload only the User).
func buildVerificationQueueItem(rec *models.VerificationRecord, docs []models.VerificationDocument) kycdto.VerificationQueueItem {
	ageHours := 0.0
	if rec.MLCompletedAt != nil {
		ageHours = time.Since(*rec.MLCompletedAt).Hours()
		if ageHours < 0 {
			ageHours = 0
		}
	}

	return kycdto.VerificationQueueItem{
		ID:               rec.ID.String(),
		UserID:           rec.UserID.String(),
		UserEmail:        rec.User.Email,
		VerificationType: string(rec.Type),
		SubmittedAt:      rec.SubmittedAt,
		MLCompletedAt:    rec.MLCompletedAt,
		AgeHours:         ageHours,
		ReviewPriority:   string(rec.ReviewPriority),
		AIScores:         parseAIScores(rec),
		DocumentURLs:     buildDocRefs(docs),
		Status:           string(rec.Status),
	}
}

func (c *VerificationController) AdminGetAutoEligibleHandler(ctx context.Context, input *kycdto.GetAutoEligibleQueueInput) (*kycdto.GetAutoEligibleQueueOutput, error) {
	// Middleware enforces admin auth; the admin ID is kept here for parity
	// with the rest of the admin handlers.
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	limit, offset := clampQueueParams(input.Limit, input.Offset)

	records, total, err := c.service.AdminGetAutoEligible(limit, offset, input.MinAgeHours)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	docsByRecord, _ := c.service.GetDocumentsForRecords(records)
	items := make([]kycdto.VerificationQueueItem, 0, len(records))
	for i := range records {
		docs := docsByRecord[records[i].ID.String()]
		items = append(items, buildVerificationQueueItem(&records[i], docs))
	}

	return &kycdto.GetAutoEligibleQueueOutput{
		Body: kycdto.GetAutoEligibleQueueResponse{
			Items:      items,
			Pagination: queuePaginationFrom(limit, offset, total),
		},
	}, nil
}

func (c *VerificationController) AdminGetManualReviewHandler(ctx context.Context, input *kycdto.GetManualReviewQueueInput) (*kycdto.GetManualReviewQueueOutput, error) {
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	limit, offset := clampQueueParams(input.Limit, input.Offset)

	records, total, err := c.service.AdminGetManualReview(input.SortBy, input.SortDir, limit, offset)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	docsByRecord, _ := c.service.GetDocumentsForRecords(records)
	items := make([]kycdto.VerificationQueueItem, 0, len(records))
	for i := range records {
		docs := docsByRecord[records[i].ID.String()]
		items = append(items, buildVerificationQueueItem(&records[i], docs))
	}

	return &kycdto.GetManualReviewQueueOutput{
		Body: kycdto.GetManualReviewQueueResponse{
			Items:      items,
			Pagination: queuePaginationFrom(limit, offset, total),
		},
	}, nil
}

func (c *VerificationController) AdminGetDetailHandler(ctx context.Context, input *kycdto.AdminGetDetailInput) (*kycdto.AdminGetDetailOutput, error) {
	if _, err := utils.GetUserIDFromHumaContext(ctx); err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	rec, err := c.service.AdminGetDetail(input.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, huma.Error404NotFound("verification record not found")
		}
		return nil, mapAdminPipelineError(err)
	}

	docs, _ := c.service.GetRecordDocuments(rec.ID.String())

	body := kycdto.AdminVerificationDetailResponse{
		ID:                     rec.ID.String(),
		UserID:                 rec.UserID.String(),
		UserEmail:              rec.User.Email,
		VerificationType:       string(rec.Type),
		Status:                 string(rec.Status),
		RejectionReason:        rec.RejectionReason,
		ReviewPriority:         string(rec.ReviewPriority),
		MLStatus:               string(rec.MLStatus),
		MLJobID:                rec.MLJobID,
		MLSubmittedAt:          rec.MLSubmittedAt,
		MLCompletedAt:          rec.MLCompletedAt,
		MLVendor:               rec.MLVendor,
		MLModelVersion:         rec.MLModelVersion,
		MLProcessingTime:       rec.MLProcessingTime,
		SubmittedAt:            rec.SubmittedAt,
		VerifiedAt:             rec.VerifiedAt,
		BulkApprovedAt:         rec.BulkApprovedAt,
		AutoApprovedAt:         rec.AutoApprovedAt,
		RejectedAt:             rec.RejectedAt,
		AIScores:               parseAIScores(rec),
		DocumentURLs:           buildDocRefs(docs),
		BulkReviewRequestedAt:  rec.BulkReviewRequestedAt,
		AdminReviewRequestedAt: rec.AdminReviewRequestedAt,
	}
	if rec.AdminReviewRequestedBy != nil {
		body.AdminReviewRequestedBy = rec.AdminReviewRequestedBy.String()
	}

	return &kycdto.AdminGetDetailOutput{Body: body}, nil
}

func (c *VerificationController) AdminBulkApproveHandler(ctx context.Context, input *kycdto.AdminBulkApproveInput) (*kycdto.AdminBulkApproveOutput, error) {
	adminID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	// 400 for an empty list (body minItems catches it too, but the service
	// boundary stays explicit for direct calls).
	if len(input.Body.VerificationIDs) == 0 {
		return nil, huma.Error400BadRequest("verification_ids must not be empty")
	}

	approvedCount, err := c.service.AdminBulkApprove(input.Body.VerificationIDs, adminID)
	if err != nil {
		return nil, mapAdminPipelineError(err)
	}

	return &kycdto.AdminBulkApproveOutput{
		Body: kycdto.BulkApproveResponse{
			ApprovedCount: approvedCount,
			Message:       "Verifications approved successfully",
		},
	}, nil
}

func (c *VerificationController) AdminManualActionHandler(ctx context.Context, input *kycdto.AdminManualActionInput) (*kycdto.AdminManualActionOutput, error) {
	adminID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	action := strings.ToUpper(strings.TrimSpace(input.Body.Action))

	// REJECT requires a reason; APPROVE carries the optional manual note.
	reason := input.Body.ManualNote
	if action == "REJECT" {
		if strings.TrimSpace(input.Body.RejectionReason) == "" {
			return nil, huma.Error400BadRequest("rejection_reason is required when action is REJECT")
		}
		reason = input.Body.RejectionReason
	}

	if err := c.service.AdminManualAction(input.ID, action, adminID, reason); err != nil {
		return nil, mapAdminPipelineError(err)
	}

	msg := "Verification approved successfully"
	if action == "REJECT" {
		msg = "Verification rejected successfully"
	}
	return &kycdto.AdminManualActionOutput{
		Body: kycdto.VerificationMessageResponse{Message: msg},
	}, nil
}

func (c *VerificationController) AdminEscalateHandler(ctx context.Context, input *kycdto.AdminEscalateInput) (*kycdto.AdminEscalateOutput, error) {
	adminID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	if strings.TrimSpace(input.Body.Reason) == "" {
		return nil, huma.Error400BadRequest("reason is required to escalate for manual review")
	}

	if err := c.service.AdminEscalateToManual(input.ID, adminID, input.Body.Reason); err != nil {
		return nil, mapAdminPipelineError(err)
	}

	return &kycdto.AdminEscalateOutput{
		Body: kycdto.VerificationMessageResponse{Message: "Verification escalated to manual review"},
	}, nil
}
