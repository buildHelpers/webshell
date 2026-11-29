package terminal

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCanonicalOrigin(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"HTTPS://Console.Example:443", "https://console.example"},
		{"https://Console.Example:8443", "https://console.example:8443"},
		{"https://[2001:0DB8::1]:443", "https://[2001:db8::1]"},
		{"https://[::1]:8443", "https://[::1]:8443"},
		{"https://console.example.", "https://console.example."},
		{"http://console.example", ""},
		{"null", ""},
		{"https://", ""},
		{"https://user@console.example", ""},
		{"https://console.example/", ""},
		{"https://console.example?", ""},
		{"https://console.example?q=1", ""},
		{"https://console.example#", ""},
		{"https://console.example#fragment", ""},
		{"https://console.example:", ""},
		{"https://console.example:65536", ""},
		{"https://*.example", ""},
		{"https://[%3A%3A1]", ""},
		{"https://[console.example]", ""},
		{"https://console.example,https://other.example", ""},
		{"https://console.example https://other.example", ""},
	} {
		if got := canonicalOrigin(tc.raw); got != tc.want {
			t.Errorf("canonicalOrigin(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestExpiredTicket(t *testing.T) {
	tickets := emptyTickets(t)
	if !tickets.add("expired", "https://example.test", "example.test", time.Now().Add(-ticketTTL)) {
		t.Fatal("could not add ticket fixture")
	}
	if tickets.authorize(browserUpgrade("expired")) {
		t.Fatal("expired ticket was accepted")
	}
}

func TestTicketIsServerLocalAndConsumedOnce(t *testing.T) {
	tickets := emptyTickets(t)
	if !tickets.add("single-use", "https://example.test", "example.test", time.Now()) {
		t.Fatal("could not add ticket fixture")
	}
	if emptyTickets(t).authorize(browserUpgrade("single-use")) {
		t.Fatal("a different server accepted the ticket")
	}

	const attempts = 12
	start := make(chan struct{})
	results := make(chan bool, attempts)
	var wait sync.WaitGroup
	for range attempts {
		wait.Go(func() {
			<-start
			results <- tickets.authorize(browserUpgrade("single-use"))
		})
	}
	close(start)
	wait.Wait()
	close(results)

	var accepted int
	for result := range results {
		if result {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d simultaneous uses, want 1", accepted)
	}
}

func emptyTickets(t *testing.T) *Tickets {
	t.Helper()
	tickets, err := NewTickets("")
	if err != nil {
		t.Fatal(err)
	}
	return tickets
}

func browserUpgrade(ticket string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "https://example.test/ws", nil)
	request.Header.Set("Origin", "https://example.test")
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Protocol", "webshell, "+ticket)
	return request
}
