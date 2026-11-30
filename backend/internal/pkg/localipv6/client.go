package localipv6

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

type Client struct{ http *http.Client }

func NewClient(socket string) *Client {
	return &Client{http: &http.Client{Timeout: 90 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		},
		MaxIdleConns: 8, MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second,
	}}}
}

func FromEnvironment() Manager {
	socket := strings.TrimSpace(os.Getenv("SUB2API_LOCAL_IPV6_SOCKET"))
	if socket == "" {
		return nil
	}
	return NewClient(socket)
}

func (c *Client) request(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, "http://local-ipv6"+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(r)
	if err != nil {
		return fmt.Errorf("local IPv6 agent unavailable: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e APIError
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = "local IPv6 operation failed"
		}
		return &RemoteError{Code: resp.StatusCode, Message: e.Error}
	}
	return json.Unmarshal(b, output)
}
func (c *Client) Status(ctx context.Context) (*Status, error) {
	var out Status
	err := c.request(ctx, "GET", "/v1/status", nil, &out)
	return &out, err
}
func (c *Client) Snapshot(ctx context.Context) ([]Entry, error) {
	var out []Entry
	err := c.request(ctx, "GET", "/v1/entries", nil, &out)
	return out, err
}
func (c *Client) Mutate(ctx context.Context, m Mutation) ([]Entry, error) {
	var out []Entry
	err := c.request(ctx, "POST", "/v1/entries", m, &out)
	return out, err
}
