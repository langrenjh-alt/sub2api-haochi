package service

import (
	"context"
	"fmt"
	"time"
)

// resolveOpenAIAccountProxyURL fails closed for an explicitly assigned proxy.
// Database/cache misses must never silently change the account's public IP.
func resolveOpenAIAccountProxyURL(ctx context.Context, account *Account, repo ProxyRepository) (string, error) {
	if account == nil || account.ProxyID == nil {
		return "", nil
	}
	p := account.Proxy
	if p == nil || p.ID != *account.ProxyID {
		if repo == nil {
			return "", fmt.Errorf("account %d proxy %d is unavailable", account.ID, *account.ProxyID)
		}
		var err error
		p, err = repo.GetByID(ctx, *account.ProxyID)
		if err != nil || p == nil {
			return "", fmt.Errorf("account %d proxy %d could not be loaded", account.ID, *account.ProxyID)
		}
	}
	if p.Host == "" || p.Port <= 0 || (p.Status != "" && p.Status != StatusActive) || p.IsExpired(time.Now()) {
		return "", fmt.Errorf("account %d assigned proxy is not usable", account.ID)
	}
	return p.URL(), nil
}
