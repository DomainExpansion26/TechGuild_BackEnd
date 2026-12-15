package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"techguild-backend/apperrors"
	"techguild-backend/integrations/paymentprovider"
	walletdto "techguild-backend/modules/wallet/dto"
	walletrepo "techguild-backend/modules/wallet/repository"

	"techguild-backend/config"
	"techguild-backend/models"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

var ()

type PayoutMethodService struct {
	cfg      *config.Config
	provider paymentprovider.PaymentProvider
	repo     walletrepo.PayoutMethodRepository
}

func NewPayoutMethodService(cfg *config.Config, provider paymentprovider.PaymentProvider) *PayoutMethodService {
	return &PayoutMethodService{
		cfg:      cfg,
		provider: provider,
		repo:     walletrepo.NewPayoutMethodRepository(),
	}
}

// AddPayoutMethod creates a payout destination by sending raw details to
// the provider. Only masked/non-sensitive metadata is persisted.
func (s *PayoutMethodService) AddPayoutMethod(userIDStr string, req walletdto.AddPayoutMethodRequest) (*walletdto.PayoutMethodResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid user id")
	}

	if err := validatePayoutMethodRequest(req); err != nil {
		return nil, err
	}

	// Build provider request with raw details
	fundReq := paymentprovider.FundAccountRequest{
		Type:          req.Type,
		AccountHolder: derefString(req.AccountHolder),
		AccountNumber: derefString(req.AccountNumber),
		IFSC:          derefString(req.IFSC),
		VPA:           derefString(req.VPA),
		Last4:         derefString(req.Last4),
		Brand:         derefString(req.Brand),
	}

	result, err := s.provider.CreatePayoutFundAccount(fundReq)
	if err != nil {
		log.Printf("provider fund account creation failed for user=%s: %v", userIDStr, err)
		return nil, apperrors.ErrPaymentProviderFailed
	}

	method := &models.PayoutMethod{
		UserID:           userID,
		Purpose:          models.PayoutMethodPurpose(req.Purpose),
		Type:             models.PayoutMethodType(req.Type),
		Provider:         req.Provider,
		ProviderMethodID: &result.ProviderFundAccountID,
		BankName:         req.BankName,
		AccountHolder:    req.AccountHolder,
		IFSC:             req.IFSC,
		VPA:              req.VPA,
		Last4:            req.Last4,
		Brand:            req.Brand,
		Status:           models.PayoutMethodStatus(result.Status),
	}
	if result.MaskedAccount != "" {
		method.MaskedAccount = &result.MaskedAccount
	}

	// PAY-102: keep the provider's failure reason so a rejected destination can
	// be diagnosed without re-querying the provider.
	if result.FailureReason != "" {
		method.FailureReason = &result.FailureReason
	}

	// Keep the beneficiary contact + raw provider status so an orphaned contact
	// or a stuck pending_verification row can be diagnosed later.
	if meta, err := json.Marshal(map[string]string{
		"contact_id": result.ProviderContactID,
		"raw_status": result.RawStatus,
	}); err == nil {
		method.Metadata = datatypes.JSON(meta)
	}

	if err := s.repo.Create(method); err != nil {
		log.Printf("failed to store payout method for user=%s: %v", userIDStr, err)
		return nil, errors.New("failed to save payout method")
	}

	// Set primary if requested AND verified
	if req.SetPrimary && method.Status == models.PayoutMethodStatusVerified {
		if err := s.repo.SetPrimary(method.ID, userID); err != nil {
			log.Printf("failed to set primary payout method=%s user=%s: %v", method.ID, userIDStr, err)
		} else {
			method.IsPrimary = true
		}
	}

	return toPayoutMethodResponse(method), nil
}

func (s *PayoutMethodService) ListPayoutMethods(userIDStr string) (*walletdto.ListPayoutMethodsResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid user id")
	}

	methods, err := s.repo.ListByUser(userID)
	if err != nil {
		log.Printf("list payout methods failed for user=%s: %v", userIDStr, err)
		return nil, errors.New("failed to fetch payout methods")
	}

	resp := &walletdto.ListPayoutMethodsResponse{
		Methods: make([]walletdto.PayoutMethodResponse, 0, len(methods)),
	}
	for i := range methods {
		resp.Methods = append(resp.Methods, *toPayoutMethodResponse(&methods[i]))
	}
	return resp, nil
}

func (s *PayoutMethodService) SetPrimaryPayoutMethod(userIDStr, methodIDStr string) (*walletdto.PayoutMethodResponse, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid user id")
	}
	methodID, err := uuid.Parse(methodIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid method id")
	}

	if err := s.repo.SetPrimary(methodID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrPayoutMethodNotFound
		}
		if strings.Contains(err.Error(), "must be verified") {
			return nil, apperrors.ErrPayoutNotVerified
		}
		log.Printf("set primary payout failed for method=%s user=%s: %v", methodID, userIDStr, err)
		return nil, errors.New("failed to set primary payout method")
	}

	method, err := s.repo.GetByIDAndUser(methodID, userID)
	if err != nil {
		return nil, apperrors.ErrPayoutMethodNotFound
	}
	return toPayoutMethodResponse(method), nil
}

func (s *PayoutMethodService) DeletePayoutMethod(userIDStr, methodIDStr string) error {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return fmt.Errorf("invalid user id")
	}
	methodID, err := uuid.Parse(methodIDStr)
	if err != nil {
		return fmt.Errorf("invalid method id")
	}

	method, err := s.repo.GetByIDAndUser(methodID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrPayoutMethodNotFound
		}
		return err
	}

	// Best-effort provider cleanup
	if method.ProviderMethodID != nil && *method.ProviderMethodID != "" {
		if err := s.provider.DeletePayoutFundAccount(*method.ProviderMethodID); err != nil {
			log.Printf("provider fund account delete failed for method=%s: %v (continuing)", methodID, err)
		}
	}

	if err := s.repo.Delete(methodID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrPayoutMethodNotFound
		}
		log.Printf("local payout delete failed for method=%s user=%s: %v", methodID, userIDStr, err)
		return errors.New("failed to delete payout method")
	}
	return nil
}

// -------- helpers --------

func validatePayoutMethodRequest(req walletdto.AddPayoutMethodRequest) error {
	if req.Provider == "" {
		return fmt.Errorf("%w: provider is required", apperrors.ErrPayoutValidation)
	}
	switch req.Type {
	case "bank":
		if req.AccountHolder == nil || *req.AccountHolder == "" {
			return fmt.Errorf("%w: account_holder is required for bank", apperrors.ErrPayoutValidation)
		}
		if req.AccountNumber == nil || *req.AccountNumber == "" {
			return fmt.Errorf("%w: account_number is required for bank", apperrors.ErrPayoutValidation)
		}
		if req.IFSC == nil || *req.IFSC == "" {
			return fmt.Errorf("%w: ifsc is required for bank", apperrors.ErrPayoutValidation)
		}
	case "upi":
		if req.VPA == nil || *req.VPA == "" {
			return fmt.Errorf("%w: vpa is required for upi", apperrors.ErrPayoutValidation)
		}
	case "card":
		if req.Last4 == nil || *req.Last4 == "" {
			return fmt.Errorf("%w: last4 is required for card", apperrors.ErrPayoutValidation)
		}
	case "wallet":
		// nothing extra
	default:
		return fmt.Errorf("%w: invalid type %s", apperrors.ErrPayoutValidation, req.Type)
	}
	return nil
}

func toPayoutMethodResponse(m *models.PayoutMethod) *walletdto.PayoutMethodResponse {
	resp := &walletdto.PayoutMethodResponse{
		ID:        m.ID.String(),
		Type:      string(m.Type),
		Purpose:   string(m.Purpose),
		Status:    string(m.Status),
		Provider:  m.Provider,
		IsPrimary: m.IsPrimary,
		CreatedAt: m.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt: m.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if m.BankName != nil {
		resp.BankName = *m.BankName
	}
	if m.AccountHolder != nil {
		resp.AccountHolder = *m.AccountHolder
	}
	if m.MaskedAccount != nil {
		resp.MaskedAccount = *m.MaskedAccount
	}
	if m.IFSC != nil {
		resp.IFSC = *m.IFSC
	}
	if m.VPA != nil {
		resp.VPA = paymentprovider.MaskVPA(*m.VPA)
	}
	if m.Last4 != nil {
		resp.Last4 = *m.Last4
	}
	if m.Brand != nil {
		resp.Brand = *m.Brand
	}
	return resp
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
