package localipv6

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (a *Agent) ControlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/entries", func(w http.ResponseWriter, r *http.Request) {
		out, err := a.Snapshot(r.Context())
		if err != nil {
			writeError(w, 503, err)
			return
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		s, err := a.Status(r.Context())
		if err != nil {
			writeError(w, 503, err)
			return
		}
		writeJSON(w, s)
	})
	mux.HandleFunc("POST /v1/entries", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		defer r.Body.Close()
		var m Mutation
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			writeError(w, 400, errors.New("invalid mutation JSON"))
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			writeError(w, 400, errors.New("unexpected trailing JSON"))
			return
		}
		out, err := a.Mutate(r.Context(), m)
		if err != nil {
			writeError(w, 409, err)
			return
		}
		writeJSON(w, out)
	})
	return mux
}
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(APIError{Error: err.Error()})
}

func (a *Agent) authorize(r *http.Request) (Entry, func(), bool) {
	raw := r.Header.Get("Proxy-Authorization")
	if len(raw) > 512 || !strings.HasPrefix(raw, "Basic ") {
		return Entry{}, nil, false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(raw, "Basic "))
	if err != nil {
		return Entry{}, nil, false
	}
	id, password, ok := strings.Cut(string(decoded), ":")
	if !ok || !validID(id) {
		return Entry{}, nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.state.Entries[id]
	if !ok || !e.Enabled {
		return Entry{}, nil, false
	}
	sum := sha256.Sum256([]byte(password))
	hash := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(hash), []byte(e.PasswordHash)) != 1 {
		return Entry{}, nil, false
	}
	a.active[id]++
	var once sync.Once
	release := func() {
		once.Do(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.active[id]--
			if a.active[id] == 0 {
				delete(a.active, id)
			}
		})
	}
	return e.Entry, release, true
}

func publicDestination(ip netip.Addr, allocation netip.Prefix) bool {
	if !ip.Is6() || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || allocation.Contains(ip) {
		return false
	}
	for _, s := range []string{"2001:db8::/32", "2001::/32", "2002::/16", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}

func (a *Agent) dial(ctx context.Context, source, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errors.New("destination must include host and port")
	}
	p, err := strconv.Atoi(port)
	if err != nil || (p != 80 && p != 443) {
		return nil, errors.New("only destination ports 80 and 443 are allowed")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var ips []netip.Addr
	if ip, e := netip.ParseAddr(host); e == nil {
		ips = []netip.Addr{ip}
	} else {
		resolved, e := net.DefaultResolver.LookupNetIP(ctx, "ip6", host)
		if e != nil {
			return nil, errors.New("destination has no reachable IPv6 DNS result")
		}
		ips = resolved
	}
	var last error = errors.New("destination has no public IPv6 address")
	for _, ip := range ips {
		if !publicDestination(ip, a.cfg.Prefix) {
			continue
		}
		d := net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}}
		conn, e := d.DialContext(ctx, "tcp6", net.JoinHostPort(ip.String(), port))
		if e == nil {
			return conn, nil
		}
		last = e
	}
	return nil, fmt.Errorf("fixed IPv6 connection failed: %w", last)
}

func stripHopHeaders(h http.Header) {
	for _, v := range h.Values("Connection") {
		for _, key := range strings.Split(v, ",") {
			h.Del(strings.TrimSpace(key))
		}
	}
	for _, key := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(key)
	}
}

func (a *Agent) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e, release, ok := a.authorize(r)
		if !ok {
			w.Header().Set("Proxy-Authenticate", `Basic realm="local-ipv6"`)
			http.Error(w, "proxy authentication required", 407)
			return
		}
		defer release()
		if r.Method == http.MethodConnect {
			upstream, err := a.dial(r.Context(), e.Address, r.Host)
			if err != nil {
				http.Error(w, "IPv6 upstream connection failed", 502)
				return
			}
			defer upstream.Close()
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "CONNECT unavailable", 500)
				return
			}
			client, buffer, err := hijacker.Hijack()
			if err != nil {
				return
			}
			defer client.Close()
			if _, err = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
				return
			}
			if err = buffer.Flush(); err != nil {
				return
			}
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(upstream, buffer); done <- struct{}{} }()
			go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
			<-done
			_ = upstream.Close()
			_ = client.Close()
			<-done
			return
		}
		if r.URL.Scheme != "http" || r.URL.Host == "" || r.URL.User != nil {
			http.Error(w, "absolute HTTP proxy URL required", 400)
			return
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		stripHopHeaders(out.Header)
		transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second,
			DialContext: func(ctx context.Context, _, address string) (net.Conn, error) { return a.dial(ctx, e.Address, address) }}
		defer transport.CloseIdleConnections()
		resp, err := transport.RoundTrip(out)
		if err != nil {
			http.Error(w, "IPv6 upstream request failed", 502)
			return
		}
		defer resp.Body.Close()
		stripHopHeaders(resp.Header)
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}
