// Package localipv6 implements a privileged, narrowly scoped local IPv6 helper.
// The application talks to it over a permission-restricted Unix socket; the
// HTTP proxy listens only on loopback and authenticates every connection.
package localipv6

import (
	"context"
	"fmt"
)

const MaxBatch = 200

type Entry struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Enabled bool   `json:"enabled"`
}

type Upsert struct {
	Entry
	Password string `json:"password"`
}

type Mutation struct {
	Upsert []Upsert `json:"upsert,omitempty"`
	Delete []string `json:"delete,omitempty"`
}

type Status struct {
	Enabled        bool     `json:"enabled"`
	Prefix         string   `json:"prefix"`
	Excluded       []string `json:"excluded"`
	Interface      string   `json:"interface"`
	ProxyHost      string   `json:"proxy_host"`
	ProxyPort      int      `json:"proxy_port"`
	Entries        int      `json:"entries"`
	Bound          int      `json:"bound"`
	Connections    int      `json:"connections"`
	MaxBatch       int      `json:"max_batch"`
	ReconcileError string   `json:"reconcile_error,omitempty"`
}

type Manager interface {
	Status(context.Context) (*Status, error)
	Snapshot(context.Context) ([]Entry, error)
	Mutate(context.Context, Mutation) ([]Entry, error)
}

type APIError struct {
	Status int    `json:"-"`
	Error  string `json:"error"`
}

func (e *APIError) String() string {
	return fmt.Sprintf("local IPv6 agent (%d): %s", e.Status, e.Error)
}

type RemoteError struct {
	Code    int
	Message string
}

func (e *RemoteError) Error() string { return e.Message }
