package service

import (
	"context"
	"fmt"
)

// admin-siwc.go wires the SIWC authorization lifecycle into AdminService so the
// existing admin OpenAI OAuth handler can expose it without new wiring.

func (s *adminServiceImpl) siwcAccount(ctx context.Context, id int64) (*Account, error) {
	if s == nil || s.accountRepo == nil {
		return nil, fmt.Errorf("account repository is not available")
	}
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if account == nil {
		return nil, fmt.Errorf("account %d not found", id)
	}
	if account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth {
		return nil, fmt.Errorf("SIWC only supports openai oauth accounts")
	}
	if account.IsCredentialShadow() {
		return nil, fmt.Errorf("SIWC is not available for credential shadow accounts")
	}
	return account, nil
}

// SIWCAuthorizeURL starts a SIWC authorization attempt.
func (s *adminServiceImpl) SIWCAuthorizeURL(ctx context.Context, id int64) (*SIWCAuthURLResult, error) {
	account, err := s.siwcAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.siwcManager == nil {
		return nil, fmt.Errorf("SIWC manager is not available")
	}
	return s.siwcManager.AuthorizeURL(ctx, account, "")
}

// SIWCExchange completes a SIWC authorization attempt from a callback URL.
func (s *adminServiceImpl) SIWCExchange(ctx context.Context, id int64, sessionID, callback string) (SIWCStatusView, error) {
	account, err := s.siwcAccount(ctx, id)
	if err != nil {
		return SIWCStatusView{}, err
	}
	if s.siwcManager == nil {
		return SIWCStatusView{}, fmt.Errorf("SIWC manager is not available")
	}
	return s.siwcManager.ExchangeCallback(ctx, account, sessionID, callback)
}

// SIWCStatus returns the current SIWC authorization state.
func (s *adminServiceImpl) SIWCStatus(ctx context.Context, id int64) (SIWCStatusView, error) {
	account, err := s.siwcAccount(ctx, id)
	if err != nil {
		return SIWCStatusView{}, err
	}
	return SIWCStatusOf(account), nil
}

// SIWCRefresh forces a token refresh.
func (s *adminServiceImpl) SIWCRefresh(ctx context.Context, id int64) (SIWCStatusView, error) {
	account, err := s.siwcAccount(ctx, id)
	if err != nil {
		return SIWCStatusView{}, err
	}
	if s.siwcManager == nil {
		return SIWCStatusView{}, fmt.Errorf("SIWC manager is not available")
	}
	if _, err := s.siwcManager.Refresh(ctx, account); err != nil {
		return SIWCStatusOf(account), err
	}
	if fresh, err := s.accountRepo.GetByID(ctx, id); err == nil && fresh != nil {
		account = fresh
	}
	return SIWCStatusOf(account), nil
}

// SIWCRevoke revokes the SIWC refresh token and clears local credentials.
func (s *adminServiceImpl) SIWCRevoke(ctx context.Context, id int64) (bool, error) {
	account, err := s.siwcAccount(ctx, id)
	if err != nil {
		return false, err
	}
	if s.siwcManager == nil {
		return false, fmt.Errorf("SIWC manager is not available")
	}
	return s.siwcManager.Revoke(ctx, account)
}

// SIWCProbe calls the SIWC model catalog with the account token.
func (s *adminServiceImpl) SIWCProbe(ctx context.Context, id int64) (*SIWCProbeResult, error) {
	account, err := s.siwcAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.siwcManager == nil {
		return nil, fmt.Errorf("SIWC manager is not available")
	}
	models, probeErr := s.siwcManager.Probe(ctx, account)
	if fresh, err := s.accountRepo.GetByID(ctx, id); err == nil && fresh != nil {
		account = fresh
	}
	result := &SIWCProbeResult{Status: SIWCStatusOf(account)}
	for _, model := range models {
		result.Models = append(result.Models, SIWCProbeModel{
			Slug:        model.Slug,
			DisplayName: model.DisplayName,
			Visibility:  model.Visibility,
		})
	}
	result.Count = len(result.Models)
	return result, probeErr
}
