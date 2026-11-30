// ipv6-agent owns only its journaled /128 addresses. It never changes routes,
// sysctls or addresses belonging to other services.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localipv6"
)

func main() {
	prefix, err := netip.ParsePrefix(os.Getenv("LOCAL_IPV6_PREFIX"))
	if err != nil {
		log.Fatal(err)
	}
	cfg := localipv6.Config{Prefix: prefix, Interface: os.Getenv("LOCAL_IPV6_INTERFACE"), Listen: os.Getenv("LOCAL_IPV6_LISTEN"), Socket: os.Getenv("LOCAL_IPV6_SOCKET"), StateFile: os.Getenv("LOCAL_IPV6_STATE")}
	for _, s := range strings.Split(os.Getenv("LOCAL_IPV6_EXCLUDED"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			p, e := netip.ParsePrefix(s)
			if e != nil {
				log.Fatal(e)
			}
			cfg.Excluded = append(cfg.Excluded, p)
		}
	}
	if cfg.Interface == "" || cfg.Socket == "" || cfg.StateFile == "" {
		log.Fatal("interface, Unix socket and state file are required")
	}
	if os.Getenv("LOCAL_IPV6_DRY_RUN") == "true" {
		log.Fatal("dry-run is not a production address manager")
	}
	agent, err := localipv6.NewAgent(cfg, localipv6.LinuxAddresses{Interface: cfg.Interface})
	if err != nil {
		log.Fatal(err)
	}
	// Single owner of the state and control socket. flock is implemented in
	// the Linux systemd unit; the process refuses an existing live socket.
	if c, e := net.DialTimeout("unix", cfg.Socket, time.Second); e == nil {
		_ = c.Close()
		log.Fatal("another IPv6 agent is listening")
	}
	if err = os.MkdirAll(filepath.Dir(cfg.Socket), 0750); err != nil {
		log.Fatal(err)
	}
	if err = os.Remove(cfg.Socket); err != nil && !os.IsNotExist(err) {
		log.Fatal(err)
	}
	if err = agent.Reconcile(context.Background()); err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("unix", cfg.Socket)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	defer os.Remove(cfg.Socket)
	if err = os.Chmod(cfg.Socket, 0660); err != nil {
		log.Fatal(err)
	}
	control := &http.Server{Handler: agent.ControlHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
	proxy := &http.Server{Addr: cfg.Listen, Handler: agent.ProxyHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
	errorsCh := make(chan error, 2)
	go func() { errorsCh <- control.Serve(listener) }()
	go func() { errorsCh <- proxy.ListenAndServe() }()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := agent.Reconcile(ctx); err != nil {
					log.Printf("IPv6 reconcile failed: %v", err)
				}
			}
		}
	}()
	log.Printf("fixed IPv6 agent ready on %s; control=%s", cfg.Listen, cfg.Socket)
	select {
	case <-ctx.Done():
	case err := <-errorsCh:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server failed: %v", err)
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = control.Shutdown(shutdown)
	_ = proxy.Shutdown(shutdown)
}
