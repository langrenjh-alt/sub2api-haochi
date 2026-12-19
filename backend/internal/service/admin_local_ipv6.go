package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localipv6"
)

const ProxyKindLocalIPv6 = "local_ipv6"
const ProxyKindExternal = "external"

type LocalIPv6Admin interface {
	LocalIPv6Status(context.Context) (*localipv6.Status, error)
	CreateLocalIPv6Batch(context.Context, int, string) ([]Proxy, error)
}

func localIPv6Error(err error) error {
	if err == nil {
		return nil
	}
	var remote *localipv6.RemoteError
	if errors.As(err, &remote) {
		return infraerrors.New(remote.Code, "LOCAL_IPV6_OPERATION_FAILED", remote.Message)
	}
	return infraerrors.New(503, "LOCAL_IPV6_UNAVAILABLE", err.Error())
}
func (s *adminServiceImpl) LocalIPv6Status(ctx context.Context) (*localipv6.Status, error) {
	if s.localIPv6 == nil {
		return &localipv6.Status{Enabled: false, MaxBatch: localipv6.MaxBatch}, nil
	}
	status, err := s.localIPv6.Status(ctx)
	return status, localIPv6Error(err)
}
func secretHex(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func proxyAgentEntry(p *Proxy) localipv6.Upsert {
	return localipv6.Upsert{Entry: localipv6.Entry{ID: p.LocalIPv6ID, Address: p.LocalIPv6Address, Enabled: p.Status == StatusActive}, Password: p.Password}
}

func (s *adminServiceImpl) provisionLocalIPv6(ctx context.Context, inputs []*CreateProxyInput) ([]Proxy, error) {
	if s.localIPv6 == nil {
		return nil, infraerrors.New(503, "LOCAL_IPV6_UNAVAILABLE", "local IPv6 agent is not configured")
	}
	s.localIPv6Mu.Lock()
	defer s.localIPv6Mu.Unlock()
	status, err := s.localIPv6.Status(ctx)
	if err != nil {
		return nil, localIPv6Error(err)
	}
	if !status.Enabled {
		return nil, infraerrors.New(503, "LOCAL_IPV6_UNAVAILABLE", "local IPv6 agent is disabled")
	}
	if len(inputs) < 1 || len(inputs) > localipv6.MaxBatch {
		return nil, infraerrors.BadRequest("INVALID_LOCAL_IPV6_BATCH", "batch size must be 1..200")
	}
	mutation := localipv6.Mutation{}
	records := make([]Proxy, 0, len(inputs))
	ids := make([]string, 0, len(inputs))
	for _, input := range inputs {
		id, err := secretHex(16)
		if err != nil {
			return nil, err
		}
		password, err := secretHex(32)
		if err != nil {
			return nil, err
		}
		if input.ExpiresAt != nil || input.BackupProxyID != nil || (input.FallbackMode != "" && input.FallbackMode != FallbackModeNone) {
			return nil, infraerrors.BadRequest("LOCAL_IPV6_FIXED_EXIT", "local IPv6 proxies do not allow expiry or fallback; disable or delete them explicitly")
		}
		p := Proxy{Kind: ProxyKindLocalIPv6, LocalIPv6ID: id, LocalIPv6Address: strings.TrimSpace(input.LocalIPv6Address), Name: input.Name, Protocol: "http", Host: status.ProxyHost, Port: status.ProxyPort, Username: id, Password: password, Status: StatusActive, ReadinessStatus: ProxyReadinessPending, FallbackMode: FallbackModeNone, ExpiryWarnDays: 7}
		records = append(records, p)
		mutation.Upsert = append(mutation.Upsert, proxyAgentEntry(&p))
		ids = append(ids, id)
	}
	entries, err := s.localIPv6.Mutate(ctx, mutation)
	if err != nil {
		return nil, localIPv6Error(err)
	}
	byID := map[string]localipv6.Entry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	created := make([]int64, 0, len(records))
	rollback := func(cause error) ([]Proxy, error) {
		undo, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var failures []string
		for _, id := range created {
			if e := s.proxyRepo.Delete(undo, id); e != nil {
				failures = append(failures, fmt.Sprintf("database %d: %v", id, e))
			}
		}
		// If a database rollback fails, keep its mapping: periodic DB-authority
		// reconciliation will repair it rather than leaving a dangling proxy.
		if len(failures) == 0 {
			if _, e := s.localIPv6.Mutate(undo, localipv6.Mutation{Delete: ids}); e != nil {
				failures = append(failures, e.Error())
			}
		}
		if len(failures) > 0 {
			return nil, infraerrors.New(503, "LOCAL_IPV6_ROLLBACK_PENDING", fmt.Sprintf("%v; reconciliation pending: %s", cause, strings.Join(failures, "; ")))
		}
		return nil, cause
	}
	for i := range records {
		e, ok := byID[records[i].LocalIPv6ID]
		if !ok {
			return rollback(errors.New("agent returned incomplete batch"))
		}
		records[i].LocalIPv6Address = e.Address
		if records[i].Name == "" {
			prefix := inputs[i].LocalIPv6NamePrefix
			if prefix == "" {
				prefix = "本机IPv6"
			}
			records[i].Name = prefix + " " + e.Address
		}
		now := time.Now()
		records[i].ReadinessNextCheckAt = &now
		if err := s.proxyRepo.Create(ctx, &records[i]); err != nil {
			return rollback(err)
		}
		created = append(created, records[i].ID)
	}
	return records, nil
}

func (s *adminServiceImpl) CreateLocalIPv6Batch(ctx context.Context, count int, prefix string) ([]Proxy, error) {
	if count < 1 || count > localipv6.MaxBatch {
		return nil, infraerrors.BadRequest("INVALID_LOCAL_IPV6_BATCH", "batch size must be 1..200")
	}
	prefix = strings.TrimSpace(prefix)
	if len([]rune(prefix)) > 40 {
		return nil, infraerrors.BadRequest("INVALID_LOCAL_IPV6_NAME", "name prefix is limited to 40 characters")
	}
	inputs := make([]*CreateProxyInput, count)
	for i := range inputs {
		inputs[i] = &CreateProxyInput{Kind: ProxyKindLocalIPv6, LocalIPv6NamePrefix: prefix}
	}
	// Use auto-address names so all rows are distinct and searchable by IPv6.
	result, err := s.provisionLocalIPv6(ctx, inputs)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *adminServiceImpl) updateLocalIPv6(ctx context.Context, p *Proxy, input *UpdateProxyInput) (*Proxy, error) {
	if s.localIPv6 == nil {
		return nil, infraerrors.New(503, "LOCAL_IPV6_UNAVAILABLE", "local IPv6 agent is not configured")
	}
	s.localIPv6Mu.Lock()
	defer s.localIPv6Mu.Unlock()
	if input.LocalIPv6Address != nil {
		if locker, ok := s.proxyRepo.(interface {
			WithLocalIPv6AddressChange(context.Context, int64, func(context.Context) error) error
		}); ok {
			var out, previous *Proxy
			var changed bool
			lockCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			err := locker.WithLocalIPv6AddressChange(lockCtx, p.ID, func(c context.Context) error {
				var e error
				previous, e = s.proxyRepo.GetByID(c, p.ID)
				if previous != nil {
					snapshot := *previous
					previous = &snapshot
				}
				if e != nil {
					return e
				}
				out, e = s.updateLocalIPv6Locked(c, p, input)
				changed = e == nil && (out.LocalIPv6Address != previous.LocalIPv6Address || out.Status != previous.Status)
				return e
			})
			if err != nil && changed {
				undo, stop := context.WithTimeout(context.Background(), 30*time.Second)
				defer stop()
				// A lost COMMIT acknowledgement is ambiguous. Read authoritative DB
				// intent before compensation instead of blindly reverting a commit.
				desired, readErr := s.proxyRepo.GetByID(undo, p.ID)
				if readErr != nil {
					return nil, infraerrors.New(503, "LOCAL_IPV6_ROLLBACK_PENDING", "address transaction outcome pending reconciliation")
				}
				if _, e := s.localIPv6.Mutate(undo, localipv6.Mutation{Upsert: []localipv6.Upsert{proxyAgentEntry(desired)}}); e != nil {
					return nil, infraerrors.New(503, "LOCAL_IPV6_ROLLBACK_PENDING", "address transaction failed; reconciliation pending")
				}
			}
			return out, err
		}
	}
	return s.updateLocalIPv6Locked(ctx, p, input)
}

func (s *adminServiceImpl) updateLocalIPv6Locked(ctx context.Context, p *Proxy, input *UpdateProxyInput) (*Proxy, error) {
	// Read under the same lock as reconciliation and mutations. A caller may
	// have fetched this row before another administrator finished an edit.
	current, err := s.proxyRepo.GetByID(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	p = current
	if (input.Protocol != "" && input.Protocol != p.Protocol) || (input.Host != "" && input.Host != p.Host) || (input.Port != 0 && input.Port != p.Port) || (input.Username != nil && *input.Username != p.Username) || (input.Password != nil && *input.Password != p.Password) {
		return nil, infraerrors.BadRequest("LOCAL_IPV6_MANAGED_ENDPOINT", "local IPv6 endpoint and credentials are managed automatically")
	}
	if input.ExpiresAt != nil || input.BackupProxyID != nil || (input.FallbackMode != "" && input.FallbackMode != FallbackModeNone) {
		return nil, infraerrors.BadRequest("LOCAL_IPV6_FIXED_EXIT", "local IPv6 proxies do not allow expiry or fallback")
	}
	previous := *p
	if input.LocalIPv6Address != nil {
		ip, err := netip.ParseAddr(strings.TrimSpace(*input.LocalIPv6Address))
		if err != nil || !ip.Is6() || ip.Is4In6() {
			return nil, infraerrors.BadRequest("INVALID_LOCAL_IPV6", "a complete IPv6 address is required")
		}
		p.LocalIPv6Address = ip.String()
	}
	if input.Name != "" {
		p.Name = input.Name
	}
	if input.Status != "" {
		p.Status = input.Status
	}
	if p.Status != StatusActive && p.Status != "inactive" {
		return nil, infraerrors.BadRequest("INVALID_LOCAL_IPV6_STATUS", "local IPv6 status must be active or inactive")
	}
	if p.LocalIPv6Address != previous.LocalIPv6Address {
		count, err := s.proxyRepo.CountAccountsByProxyID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if count > 0 {
			return nil, ErrProxyInUse
		}
		now := time.Now()
		p.ReadinessStatus = ProxyReadinessPending
		p.ReadinessAttempts = 0
		p.ReadinessNextCheckAt = &now
		p.ReadinessLastError = ""
		p.ReadinessReadyAt = nil
	} else if p.Status != previous.Status && p.ReadinessStatus == ProxyReadinessPending {
		now := time.Now()
		p.ReadinessNextCheckAt = &now
		p.ReadinessLastError = ""
	}
	// Renames do not rewrite the kernel or the helper's persistent state.
	changed := p.LocalIPv6Address != previous.LocalIPv6Address || p.Status != previous.Status
	if changed {
		if _, err := s.localIPv6.Mutate(ctx, localipv6.Mutation{Upsert: []localipv6.Upsert{proxyAgentEntry(p)}}); err != nil {
			return nil, localIPv6Error(err)
		}
	}
	if err := s.proxyRepo.Update(ctx, p); err != nil {
		if changed {
			undo, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if _, e := s.localIPv6.Mutate(undo, localipv6.Mutation{Upsert: []localipv6.Upsert{proxyAgentEntry(&previous)}}); e != nil {
				return nil, infraerrors.New(503, "LOCAL_IPV6_ROLLBACK_PENDING", fmt.Sprintf("database update failed: %v; reconciliation pending: %v", err, e))
			}
		}
		return nil, err
	}
	return p, nil
}

func (s *adminServiceImpl) deleteLocalIPv6(ctx context.Context, p *Proxy) error {
	if s.localIPv6 == nil {
		return infraerrors.New(503, "LOCAL_IPV6_UNAVAILABLE", "local IPv6 agent is not configured")
	}
	s.localIPv6Mu.Lock()
	defer s.localIPv6Mu.Unlock()
	if _, err := s.localIPv6.Mutate(ctx, localipv6.Mutation{Delete: []string{p.LocalIPv6ID}}); err != nil {
		return localIPv6Error(err)
	}
	if err := s.proxyRepo.Delete(ctx, p.ID); err != nil {
		undo, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if _, e := s.localIPv6.Mutate(undo, localipv6.Mutation{Upsert: []localipv6.Upsert{proxyAgentEntry(p)}}); e != nil {
			return infraerrors.New(503, "LOCAL_IPV6_ROLLBACK_PENDING", fmt.Sprintf("database delete failed: %v; reconciliation pending: %v", err, e))
		}
		return err
	}
	return nil
}

// The DB is authoritative for administrative intent. This repairs crashes
// between the helper transaction and DB commit, without deleting any external
// proxy or any address not explicitly owned by this helper.
func (s *adminServiceImpl) reconcileLocalIPv6(ctx context.Context) error {
	if s.localIPv6 == nil {
		return nil
	}
	s.localIPv6Mu.Lock()
	defer s.localIPv6Mu.Unlock()
	proxies, err := s.proxyRepo.ListAllForFallback(ctx)
	if err != nil {
		return err
	}
	entries, err := s.localIPv6.Snapshot(ctx)
	if err != nil {
		return err
	}
	wanted := map[string]Proxy{}
	current := map[string]localipv6.Entry{}
	for _, p := range proxies {
		if p.Kind == ProxyKindLocalIPv6 {
			wanted[p.LocalIPv6ID] = p
		}
	}
	for _, e := range entries {
		current[e.ID] = e
	}
	pending := localipv6.Mutation{}
	flush := func() error {
		if len(pending.Upsert)+len(pending.Delete) == 0 {
			return nil
		}
		_, err := s.localIPv6.Mutate(ctx, pending)
		pending = localipv6.Mutation{}
		return err
	}
	for id, p := range wanted {
		e, ok := current[id]
		if !ok || e.Address != p.LocalIPv6Address || e.Enabled != (p.Status == StatusActive) {
			pending.Upsert = append(pending.Upsert, proxyAgentEntry(&p))
			if len(pending.Upsert) == localipv6.MaxBatch {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	for id := range current {
		if _, ok := wanted[id]; !ok {
			pending.Delete = append(pending.Delete, id)
			if len(pending.Delete) == localipv6.MaxBatch {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	return flush()
}
func (s *adminServiceImpl) startLocalIPv6Reconciler() {
	if s.localIPv6 == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			err := s.reconcileLocalIPv6(ctx)
			cancel()
			if err != nil {
				slog.Error("local_ipv6_reconcile_failed", "error", err)
			}
		}
	}()
}
