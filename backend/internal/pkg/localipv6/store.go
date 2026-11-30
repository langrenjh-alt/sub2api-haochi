package localipv6

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

type Config struct {
	Prefix    netip.Prefix
	Excluded  []netip.Prefix
	Interface string
	Listen    string
	Socket    string
	StateFile string
}

type AddressManager interface {
	List(context.Context) (map[string]bool, error)
	Add(context.Context, string) error
	Delete(context.Context, string) error
}

type LinuxAddresses struct {
	Interface string
	IPCommand string
}

func (m LinuxAddresses) List(ctx context.Context) (map[string]bool, error) {
	i, err := net.InterfaceByName(m.Interface)
	if err != nil {
		return nil, err
	}
	a, err := i.Addrs()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, v := range a {
		if p, e := netip.ParsePrefix(v.String()); e == nil && p.Addr().Is6() {
			out[p.Addr().String()] = true
		}
	}
	return out, nil
}
func (m LinuxAddresses) command(ctx context.Context, action, address string) error {
	if _, err := netip.ParseAddr(address); err != nil {
		return err
	}
	cmd := m.IPCommand
	if cmd == "" {
		cmd = "/usr/sbin/ip"
	}
	args := []string{"-6", "address", action, address + "/128", "dev", m.Interface}
	if action == "add" {
		// Explicit LocalAddr dialing works with a deprecated address. Keeping
		// its preferred lifetime at zero prevents new pool addresses from
		// displacing the host's existing default IPv6 source selection.
		args = append(args, "nodad", "preferred_lft", "0", "valid_lft", "forever")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if b, err := exec.CommandContext(ctx, cmd, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("IPv6 %s failed: %s", action, string(b))
	}
	return nil
}
func (m LinuxAddresses) Add(ctx context.Context, a string) error    { return m.command(ctx, "add", a) }
func (m LinuxAddresses) Delete(ctx context.Context, a string) error { return m.command(ctx, "del", a) }

type storedEntry struct {
	Entry
	PasswordHash string `json:"password_hash"`
}
type diskState struct {
	Version int                    `json:"version"`
	Cursor  uint64                 `json:"cursor"`
	Entries map[string]storedEntry `json:"entries"`
	// Owned is a write-ahead ownership journal. Reconciliation only removes
	// these exact /128 addresses, never pre-existing or unrelated addresses.
	Owned map[string]bool `json:"owned"`
}
type Agent struct {
	mu             sync.Mutex
	cfg            Config
	state          diskState
	addresses      AddressManager
	active         map[string]int
	reconcileError string
}

func NewAgent(cfg Config, addresses AddressManager) (*Agent, error) {
	if !cfg.Prefix.IsValid() || !cfg.Prefix.Addr().Is6() || cfg.Prefix.Addr().Is4In6() || cfg.Prefix.Bits() < 48 || cfg.Prefix.Bits() > 64 {
		return nil, errors.New("IPv6 prefix must be /48 through /64")
	}
	cfg.Prefix = cfg.Prefix.Masked()
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return nil, err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return nil, errors.New("proxy listener must be a loopback IP")
	}
	p, _ := strconv.Atoi(port)
	if p < 1 || p > 65535 {
		return nil, errors.New("invalid proxy port")
	}
	for _, p := range cfg.Excluded {
		if !p.IsValid() || !cfg.Prefix.Contains(p.Addr()) || p.Bits() < cfg.Prefix.Bits() {
			return nil, errors.New("excluded prefix outside allocation")
		}
	}
	a := &Agent{cfg: cfg, addresses: addresses, active: map[string]int{}, state: diskState{Version: 1, Entries: map[string]storedEntry{}, Owned: map[string]bool{}}}
	b, err := os.ReadFile(cfg.StateFile)
	if err == nil {
		if err = json.Unmarshal(b, &a.state); err != nil {
			return nil, err
		}
		if a.state.Version != 1 || a.state.Entries == nil || a.state.Owned == nil {
			return nil, errors.New("invalid agent state")
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	seen := map[string]bool{}
	for id, e := range a.state.Entries {
		if id != e.ID || !validID(id) || len(e.PasswordHash) != 64 {
			return nil, errors.New("invalid saved entry")
		}
		if err := a.validateAddress(e.Address); err != nil {
			return nil, err
		}
		if seen[e.Address] {
			return nil, errors.New("duplicate saved IPv6")
		}
		seen[e.Address] = true
	}
	for ip := range a.state.Owned {
		if err := a.validateAddress(ip); err != nil {
			return nil, err
		}
	}
	return a, nil
}
func validID(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 16 && len(s) == 32
}
func (a *Agent) validateAddress(s string) error {
	ip, err := netip.ParseAddr(s)
	if err != nil || !ip.Is6() || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || !a.cfg.Prefix.Contains(ip) {
		return errors.New("IPv6 must be a public address inside the configured allocation")
	}
	for _, p := range a.cfg.Excluded {
		if p.Contains(ip) {
			return errors.New("IPv6 belongs to an excluded existing-service subnet")
		}
	}
	b := ip.As16()
	zero := true
	for _, v := range b[8:] {
		zero = zero && v == 0
	}
	if zero {
		return errors.New("subnet router anycast address is reserved")
	}
	return nil
}
func cloneState(s diskState) diskState {
	out := diskState{Version: s.Version, Cursor: s.Cursor, Entries: map[string]storedEntry{}, Owned: map[string]bool{}}
	for k, v := range s.Entries {
		out.Entries[k] = v
	}
	for k, v := range s.Owned {
		out.Owned[k] = v
	}
	return out
}
func (a *Agent) persist(s diskState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(a.cfg.StateFile), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(a.cfg.StateFile), ".ipv6-state-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp, a.cfg.StateFile); err != nil {
		return err
	}
	// Directory fsync makes the rename durable on the Linux production host.
	if d, e := os.Open(filepath.Dir(a.cfg.StateFile)); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
func (a *Agent) reconcileLocked(ctx context.Context) error {
	bound, err := a.addresses.List(ctx)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, e := range a.state.Entries {
		wanted[e.Address] = true
		if !bound[e.Address] {
			if err := a.addresses.Add(ctx, e.Address); err != nil {
				return err
			}
			bound[e.Address] = true
		}
	}
	dirty := false
	for ip := range a.state.Owned {
		if !wanted[ip] {
			if bound[ip] {
				if err := a.addresses.Delete(ctx, ip); err != nil {
					return err
				}
			}
			delete(a.state.Owned, ip)
			dirty = true
		}
	}
	if dirty {
		return a.persist(a.state)
	}
	return nil
}
func (a *Agent) Reconcile(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.reconcileLocked(ctx)
	a.reconcileError = ""
	if err != nil {
		a.reconcileError = err.Error()
	}
	return err
}

func (a *Agent) randomAddress(s *diskState, used, bound map[string]bool) (string, error) {
	// Stratify across /64s, with crypto-random host bits. The cursor survives
	// restarts; excluded subnets are never touched. A /56 covers 256 strata.
	n := uint64(1) << uint(64-a.cfg.Prefix.Bits())
	base := a.cfg.Prefix.Addr().As16()
	for attempt := uint64(0); attempt < n*4; attempt++ {
		b := base
		sub := s.Cursor % n
		s.Cursor++
		for i := 7; i >= 0 && sub > 0; i-- {
			b[i] |= byte(sub)
			sub >>= 8
		}
		if _, err := rand.Read(b[8:]); err != nil {
			return "", err
		}
		ip := netip.AddrFrom16(b).String()
		if a.validateAddress(ip) != nil || used[ip] || bound[ip] {
			continue
		}
		return ip, nil
	}
	return "", errors.New("no available IPv6 subnet/address")
}

func (a *Agent) Mutate(ctx context.Context, m Mutation) ([]Entry, error) {
	if len(m.Upsert)+len(m.Delete) < 1 || len(m.Upsert)+len(m.Delete) > MaxBatch {
		return nil, errors.New("batch size must be between 1 and 200")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	previous := cloneState(a.state)
	next := cloneState(a.state)
	bound, err := a.addresses.List(ctx)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	used := map[string]bool{}
	for _, e := range next.Entries {
		used[e.Address] = true
	}
	for _, id := range m.Delete {
		if !validID(id) || ids[id] {
			return nil, errors.New("invalid or duplicate entry ID")
		}
		ids[id] = true
		if a.active[id] > 0 {
			return nil, errors.New("entry has active connections; retry after draining")
		}
		if e, ok := next.Entries[id]; ok {
			delete(used, e.Address)
			delete(next.Entries, id)
		}
	}
	out := make([]Entry, 0, len(m.Upsert))
	for _, input := range m.Upsert {
		if !validID(input.ID) || ids[input.ID] {
			return nil, errors.New("invalid or duplicate entry ID")
		}
		ids[input.ID] = true
		old, exists := next.Entries[input.ID]
		if input.Address == "" {
			if exists {
				input.Address = old.Address
			} else {
				input.Address, err = a.randomAddress(&next, used, bound)
				if err != nil {
					return nil, err
				}
			}
		}
		if p, e := netip.ParseAddr(input.Address); e == nil {
			input.Address = p.String()
		}
		if err := a.validateAddress(input.Address); err != nil {
			return nil, err
		}
		if (!exists || old.Address != input.Address) && (used[input.Address] || bound[input.Address]) {
			return nil, errors.New("IPv6 is already allocated or bound outside this entry")
		}
		if exists && old.Address != input.Address && a.active[input.ID] > 0 {
			return nil, errors.New("entry has active connections; retry after draining")
		}
		hash := old.PasswordHash
		if input.Password != "" {
			if len(input.Password) < 32 || len(input.Password) > 100 {
				return nil, errors.New("proxy password must contain 32..100 characters")
			}
			sum := sha256.Sum256([]byte(input.Password))
			hash = hex.EncodeToString(sum[:])
		}
		if hash == "" {
			return nil, errors.New("proxy password required")
		}
		if exists {
			delete(used, old.Address)
		}
		used[input.Address] = true
		next.Entries[input.ID] = storedEntry{Entry: input.Entry, PasswordHash: hash}
		next.Owned[input.Address] = true
		out = append(out, input.Entry)
	}
	// Commit desired state + ownership before any kernel change. Crash recovery
	// finishes that exact operation instead of orphaning an address.
	if err := a.persist(next); err != nil {
		return nil, err
	}
	a.state = next
	if err := a.reconcileLocked(ctx); err != nil {
		// Keep all attempted addresses in the ownership journal until rollback
		// has removed them. A failed compensation remains recoverable on restart.
		for ip := range next.Owned {
			previous.Owned[ip] = true
		}
		a.state = previous
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		pErr := a.persist(previous)
		rErr := a.reconcileLocked(rollbackCtx)
		return nil, fmt.Errorf("IPv6 change failed: %w; rollback persist=%v reconcile=%v", err, pErr, rErr)
	}
	return out, nil
}

func (a *Agent) Status(ctx context.Context) (*Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	bound, err := a.addresses.List(ctx)
	if err != nil {
		return nil, err
	}
	host, port, _ := net.SplitHostPort(a.cfg.Listen)
	p, _ := strconv.Atoi(port)
	s := &Status{Enabled: true, Prefix: a.cfg.Prefix.String(), Interface: a.cfg.Interface, ProxyHost: host, ProxyPort: p, Entries: len(a.state.Entries), MaxBatch: MaxBatch, ReconcileError: a.reconcileError, Excluded: []string{}}
	for _, p := range a.cfg.Excluded {
		s.Excluded = append(s.Excluded, p.String())
	}
	sort.Strings(s.Excluded)
	for _, e := range a.state.Entries {
		if bound[e.Address] {
			s.Bound++
		}
	}
	for _, n := range a.active {
		s.Connections += n
	}
	return s, nil
}

func (a *Agent) Snapshot(ctx context.Context) ([]Entry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Entry, 0, len(a.state.Entries))
	for _, e := range a.state.Entries {
		out = append(out, e.Entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
