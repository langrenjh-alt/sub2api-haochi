package siwc

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// IDTokenClaims are the verified claims sub2api persists for an account.
type IDTokenClaims struct {
	Subject string
	Email   string
	Nonce   string
	AZP     string
	Raw     map[string]any
}

type jwksKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwksCacheEntry struct {
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

var (
	jwksMu    sync.Mutex
	jwksCache = map[string]jwksCacheEntry{}
)

const jwksTTL = 30 * time.Minute

func fetchJWKS(ctx context.Context, hc *http.Client, jwksURL string) (map[string]*rsa.PublicKey, error) {
	jwksMu.Lock()
	if entry, ok := jwksCache[jwksURL]; ok && time.Since(entry.fetched) < jwksTTL && len(entry.keys) > 0 {
		keys := entry.keys
		jwksMu.Unlock()
		return keys, nil
	}
	jwksMu.Unlock()

	if hc == nil {
		hc = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("siwc: jwks http %d", resp.StatusCode)
	}
	var payload struct {
		Keys []jwksKey `json:"keys"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("siwc: decode jwks: %w", err)
	}
	keys := make(map[string]*rsa.PublicKey, len(payload.Keys))
	for _, k := range payload.Keys {
		if !strings.EqualFold(k.Kty, "RSA") || k.N == "" || k.E == "" {
			continue
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(eBytes) == 0 {
			continue
		}
		e := 0
		for _, b := range eBytes {
			e = e<<8 | int(b)
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}
		keyID := k.Kid
		if keyID == "" {
			keyID = "default"
		}
		keys[keyID] = pub
	}
	if len(keys) == 0 {
		return nil, errors.New("siwc: jwks contains no usable RSA keys")
	}
	jwksMu.Lock()
	jwksCache[jwksURL] = jwksCacheEntry{keys: keys, fetched: time.Now()}
	jwksMu.Unlock()
	return keys, nil
}

// VerifyIDToken validates a SIWC id_token signature, issuer, audience,
// lifetime, nonce (when supplied) and azp.
func VerifyIDToken(ctx context.Context, hc *http.Client, ep Endpoints, rawToken, clientID, nonce string) (*IDTokenClaims, error) {
	if strings.TrimSpace(rawToken) == "" {
		return nil, errors.New("siwc: empty id_token")
	}
	if strings.TrimSpace(clientID) == "" {
		return nil, errors.New("siwc: id_token verification requires client_id")
	}
	keys, err := fetchJWKS(ctx, hc, ep.JWKS)
	if err != nil {
		return nil, err
	}
	claims := jwt.MapClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(ep.Issuer),
		jwt.WithAudience(clientID),
		jwt.WithLeeway(5*time.Second),
	)
	token, err := parser.ParseWithClaims(rawToken, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if key, ok := keys[kid]; ok {
			return key, nil
		}
		if len(keys) == 1 {
			for _, key := range keys {
				return key, nil
			}
		}
		return nil, fmt.Errorf("siwc: no jwks key for kid %q", kid)
	})
	if err != nil {
		return nil, fmt.Errorf("siwc: verify id_token: %w", err)
	}
	if !token.Valid {
		return nil, errors.New("siwc: id_token is not valid")
	}
	out := &IDTokenClaims{Raw: map[string]any(claims)}
	if v, ok := claims["sub"].(string); ok {
		out.Subject = strings.TrimSpace(v)
	}
	if out.Subject == "" {
		return nil, errors.New("siwc: id_token missing sub")
	}
	if v, ok := claims["email"].(string); ok {
		out.Email = strings.TrimSpace(v)
	}
	if v, ok := claims["nonce"].(string); ok {
		out.Nonce = strings.TrimSpace(v)
	}
	if v, ok := claims["azp"].(string); ok {
		out.AZP = strings.TrimSpace(v)
	}
	if nonce != "" {
		if out.Nonce == "" || out.Nonce != nonce {
			return nil, errors.New("siwc: id_token nonce mismatch")
		}
	}
	if out.AZP != "" && out.AZP != clientID {
		return nil, errors.New("siwc: id_token azp mismatch")
	}
	// aud array with more than one entry requires azp == client_id.
	if aud, ok := claims["aud"].([]any); ok && len(aud) > 1 {
		if out.AZP != clientID {
			return nil, errors.New("siwc: id_token multiple audiences without matching azp")
		}
	}
	return out, nil
}
