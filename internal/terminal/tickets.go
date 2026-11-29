package terminal

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/adaptive-scale/webshell/internal/auth"
	"github.com/gorilla/websocket"
)

const (
	ticketTTL         = 30 * time.Second
	maxPendingTickets = 128
)

// Tickets authorizes a single browser connection without sending the API token
// in the WebSocket handshake. The API token remains usable in request headers.
type Tickets struct {
	allowedOrigins map[string]struct{}
	mu             sync.Mutex
	pending        map[string]terminalTicket
}

type terminalTicket struct {
	origin     string
	targetHost string
	expiresAt  time.Time
}

func NewTickets(configuredOrigins string) (*Tickets, error) {
	tickets := &Tickets{
		allowedOrigins: make(map[string]struct{}),
		pending:        make(map[string]terminalTicket),
	}
	if configuredOrigins == "" {
		return tickets, nil
	}
	for index, entry := range strings.Split(configuredOrigins, ",") {
		origin := canonicalOrigin(strings.TrimSpace(entry))
		if origin == "" {
			return nil, fmt.Errorf("TERMINAL_ALLOWED_ORIGINS entry %d must be an exact HTTPS origin", index+1)
		}
		tickets.allowedOrigins[origin] = struct{}{}
	}
	return tickets, nil
}

func (tickets *Tickets) Issue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	targetHost := canonicalTargetHost(r)
	if targetHost == "" {
		http.Error(w, "Forbidden origin", http.StatusForbidden)
		return
	}
	origins := r.Header.Values("Origin")
	var origin string
	switch len(origins) {
	case 0:
		if len(tickets.allowedOrigins) == 0 {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
		requestedOrigin, ok := readTicketOrigin(w, r)
		if !ok {
			http.Error(w, "Invalid terminal ticket request", http.StatusBadRequest)
			return
		}
		origin = canonicalOrigin(requestedOrigin)
		if _, allowed := tickets.allowedOrigins[origin]; !allowed {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
	case 1:
		origin = canonicalOrigin(origins[0])
		if origin != "https://"+targetHost {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
	default:
		http.Error(w, "Forbidden origin", http.StatusForbidden)
		return
	}

	ticket := rand.Text()
	if !tickets.add(ticket, origin, targetHost, time.Now()) {
		http.Error(w, "Too many pending terminal tickets", http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]string{"ticket": ticket})
}

// readTicketOrigin accepts one JSON object with exactly one origin field.
func readTicketOrigin(w http.ResponseWriter, r *http.Request) (string, bool) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return "", false
	}
	if key, err := decoder.Token(); err != nil || key != "origin" {
		return "", false
	}
	var origin *string
	if err := decoder.Decode(&origin); err != nil || origin == nil {
		return "", false
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return "", false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return "", false
	}
	return *origin, true
}

func (tickets *Tickets) add(ticket, origin, targetHost string, now time.Time) bool {
	tickets.mu.Lock()
	defer tickets.mu.Unlock()
	for key, pending := range tickets.pending {
		if !now.Before(pending.expiresAt) {
			delete(tickets.pending, key)
		}
	}
	if len(tickets.pending) >= maxPendingTickets {
		return false
	}
	tickets.pending[ticket] = terminalTicket{
		origin:     origin,
		targetHost: targetHost,
		expiresAt:  now.Add(ticketTTL),
	}
	return true
}

func (tickets *Tickets) authorize(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return auth.Authorized(r)
	}
	if len(origins) != 1 || !websocket.IsWebSocketUpgrade(r) {
		return false
	}
	origin := canonicalOrigin(origins[0])
	targetHost := canonicalTargetHost(r)
	if origin == "" || targetHost == "" {
		return false
	}
	protocols := websocket.Subprotocols(r)
	if len(protocols) != 2 || protocols[0] != "webshell" {
		return false
	}

	tickets.mu.Lock()
	defer tickets.mu.Unlock()
	pending, ok := tickets.pending[protocols[1]]
	if !ok || pending.origin != origin || pending.targetHost != targetHost || !time.Now().Before(pending.expiresAt) {
		return false
	}
	delete(tickets.pending, protocols[1])
	return true
}

func canonicalTargetHost(r *http.Request) string {
	// Bind to the authority used to reach WebShell, independent of forwarding headers.
	return strings.TrimPrefix(canonicalOrigin("https://"+r.Host), "https://")
}
