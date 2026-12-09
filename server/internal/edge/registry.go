// Package edge runs the tunnels: the app's control connection (WebSocket,
// then yamux) and the public traffic proxied back through it.
package edge

import (
	"errors"
	"sync"

	"github.com/hashicorp/yamux"
)

var (
	ErrInUse   = errors.New("edge: subdomain in use")
	ErrTooMany = errors.New("edge: too many tunnels open")
)

// Tunnel is one live tunnel: a public subdomain backed by an app's session.
type Tunnel struct {
	Subdomain string
	AccountID int64
	Session   *yamux.Session
}

// Registry holds the live tunnels by subdomain and counts them per account.
// It lives in memory: a tunnel exists only while its app is connected.
type Registry struct {
	mu         sync.RWMutex
	tunnels    map[string]*Tunnel
	perAccount map[int64]int
}

func NewRegistry() *Registry {
	return &Registry{
		tunnels:    map[string]*Tunnel{},
		perAccount: map[int64]int{},
	}
}

// Get returns the tunnel for a subdomain, or nil.
func (r *Registry) Get(subdomain string) *Tunnel {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tunnels[subdomain]
}

// Add registers t if its subdomain is free and its account has fewer than
// max tunnels open. Both checks happen under one lock, so concurrent
// registrations can't exceed the limit.
func (r *Registry) Add(t *Tunnel, max int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.perAccount[t.AccountID] >= max {
		return ErrTooMany
	}
	if _, taken := r.tunnels[t.Subdomain]; taken {
		return ErrInUse
	}
	r.tunnels[t.Subdomain] = t
	r.perAccount[t.AccountID]++
	return nil
}

// Remove unregisters t. It does nothing if the subdomain now belongs to a
// different tunnel, so a late cleanup can't remove a newer registration.
func (r *Registry) Remove(t *Tunnel) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tunnels[t.Subdomain] != t {
		return
	}
	delete(r.tunnels, t.Subdomain)
	if r.perAccount[t.AccountID]--; r.perAccount[t.AccountID] <= 0 {
		delete(r.perAccount, t.AccountID)
	}
}

// Count returns how many tunnels the account has open.
func (r *Registry) Count(accountID int64) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.perAccount[accountID]
}

// All returns the live tunnels, in no particular order.
func (r *Registry) All() []*Tunnel {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Tunnel, 0, len(r.tunnels))
	for _, t := range r.tunnels {
		out = append(out, t)
	}
	return out
}
