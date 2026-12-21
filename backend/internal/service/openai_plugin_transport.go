package service

import (
	"io"
	"net/http"
	"strings"
	"sync"
)

func (s *OpenAIGatewayService) SetPluginManager(manager *PluginManager) {
	s.pluginManager = manager
}

// doOpenAIUpstream 只在 OpenAI OAuth 能力绑定已启用时把真实请求交给插件。
// 插件返回标准 http.Response，响应解析、错误映射、SSE 和计费仍由现有核心链处理。
func (s *OpenAIGatewayService) doOpenAIUpstream(request *http.Request, proxyURL string, account *Account) (resp *http.Response, err error) {
	if s.team5xDispatchBlocked(request.Context(), account) {
		return nil, errTeam5xDispatchBlocked
	}
	// The account-test and health-probe transports are separate. Token preflights
	// share this transport with real inference, so exclude them here.
	if s.team5xGuard != nil && isOpenAIOAuthAccount(account) && team5xBusinessRequest(request) {
		defer func() {
			if err != nil || resp == nil {
				return
			}
			ctx := request.Context()
			if resp.StatusCode == http.StatusOK && resp.Header.Get("X-Sub2-Upstream-Transport") == "websocket" {
				// Smart WS synthesizes 200 on dispatch, before the provider replies.
				if resp.Body != nil && team5xTraffic(ctx, account) {
					resp.Body = &team5xSmartWSBody{ReadCloser: resp.Body, onData: func() {
						s.observeTeam5xResponse(ctx, account, http.StatusOK)
					}}
				}
				return
			}
			s.observeTeam5xResponse(ctx, account, resp.StatusCode)
		}()
	}
	// Compact/model fallback loops may retry inside Forward. Once a WS message
	// has been dispatched, even an internal retry must not generate it twice.
	if attempt, _ := request.Context().Value(groupSmartWSAttemptKey{}).(*groupSmartWSAttempt); attempt != nil && attempt.sent.Load() {
		if attempt.httpFallbackPending.CompareAndSwap(true, false) {
			return s.doGroupSmartWSHTTPFallback(request, account, attempt)
		}
		return nil, finishGroupSmartWSAttempt(attempt, errSmartWSAlreadyDispatched)
	}
	if account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth && account.ProxyID != nil {
		resolved, err := resolveOpenAIAccountProxyURL(request.Context(), account, nil)
		if err != nil {
			return nil, err
		}
		proxyURL = resolved
	}

	if response, handled, err := s.tryGroupSmartWS(request, proxyURL, account); handled {
		return response, err
	}

	if s.pluginManager != nil {
		response, handled, err := s.pluginManager.RoundTripOpenAIOAuth(request.Context(), request, proxyURL, account)
		if handled {
			return response, err
		}
	}
	// Compress only what goes over the wire, after every step that reads or
	// rewrites the body (including plugins) has run.
	if err := applyCodexRequestCompression(request, account); err != nil {
		return nil, err
	}
	return s.httpUpstream.Do(request, proxyURL, account.ID, account.Concurrency)
}

type team5xSmartWSBody struct {
	io.ReadCloser
	once   sync.Once
	onData func()
}

func (b *team5xSmartWSBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.once.Do(b.onData)
	}
	return n, err
}

func team5xBusinessRequest(req *http.Request) bool {
	if req == nil || req.Method != http.MethodPost || req.URL == nil {
		return false
	}
	path := strings.TrimRight(req.URL.Path, "/")
	return !strings.HasSuffix(path, "/input_tokens") && !strings.HasSuffix(path, "/count_tokens")
}

// doOpenAIAccountTestUpstream 让 OpenAI OAuth 账号测试与真实转发使用同一插件路径。
// API Key 和未命中插件的账号保持各自原有的 HTTPUpstream 行为。
func (s *AccountTestService) doOpenAIAccountTestUpstream(
	request *http.Request,
	proxyURL string,
	account *Account,
	useTLSFallback bool,
) (*http.Response, error) {
	if account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth && account.ProxyID != nil {
		resolved, err := resolveOpenAIAccountProxyURL(request.Context(), account, nil)
		if err != nil {
			return nil, err
		}
		proxyURL = resolved
	}
	if s.pluginManager != nil {
		response, handled, err := s.pluginManager.RoundTripOpenAIOAuth(request.Context(), request, proxyURL, account)
		if handled {
			return response, err
		}
	}
	if useTLSFallback {
		return s.httpUpstream.DoWithTLS(
			request,
			proxyURL,
			account.ID,
			account.Concurrency,
			s.tlsFPProfileService.ResolveTLSProfile(account),
		)
	}
	return s.httpUpstream.Do(request, proxyURL, account.ID, account.Concurrency)
}
