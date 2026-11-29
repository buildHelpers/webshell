package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/adaptive-scale/webshell/internal/config"
	"github.com/gorilla/websocket"
)

const (
	testToken  = "long-term-test-token"
	testPrefix = "/managed/"
)

func terminalTestServer(t *testing.T, allowedOrigins string) *httptest.Server {
	t.Helper()
	config.SetAuthToken(testToken)
	t.Cleanup(func() { config.SetAuthToken("") })

	mux := http.NewServeMux()
	if err := setupRoutes(mux, testPrefix, allowedOrigins); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestFixedTerminalEntry(t *testing.T) {
	server := terminalTestServer(t, "")
	client := server.Client()

	statusURL := server.URL + testPrefix + "api/v1/status"
	unauthorized, err := client.Get(statusURL)
	if err != nil {
		t.Fatal(err)
	}
	unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status API returned %s", unauthorized.Status)
	}

	request, err := http.NewRequest(http.MethodGet, statusURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+testToken)
	status, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer status.Body.Close()
	var metadata map[string]string
	if status.StatusCode != http.StatusOK || json.NewDecoder(status.Body).Decode(&metadata) != nil ||
		metadata["status"] != "healthy" || metadata["terminal_protocol"] != "origin-ticket-v1" {
		t.Fatalf("unexpected status response: %s, %v", status.Status, metadata)
	}

	response, err := client.Get(server.URL + testPrefix + "terminal")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("fixed terminal page returned %s", response.Status)
	}

	tokenHeader := http.Header{"X-Auth-Token": {testToken}}
	postTerminalTicket(t, server, `{"origin":"https://client.example"}`, tokenHeader, http.StatusForbidden)

	headers := tokenHeader.Clone()
	headers.Set("Origin", "https://client.example")
	postTerminalTicket(t, server, "", headers, http.StatusForbidden)

	headers.Set("Origin", server.URL)
	ticket := postTerminalTicket(t, server, "", headers, http.StatusOK)
	protocols := []string{"webshell", ticket}
	browser := http.Header{"Origin": {server.URL}}
	dialTerminal(t, server, browser, protocols, http.StatusSwitchingProtocols)
	dialTerminal(t, server, browser, protocols, http.StatusUnauthorized)

	native := http.Header{"Authorization": {"Bearer " + testToken}}
	dialTerminal(t, server, native, nil, http.StatusSwitchingProtocols)
	native.Set("Origin", server.URL)
	dialTerminal(t, server, native, nil, http.StatusUnauthorized)
}

func TestRegisteredTerminalTicket(t *testing.T) {
	const registeredHost = "terminal.example"
	const clientOrigin = "https://console.example"
	const body = `{"origin":"HTTPS://Console.Example:443"}`

	server := terminalTestServer(t, clientOrigin+", https://other.example:8443")
	service := http.Header{
		"Authorization": {"Bearer " + testToken},
		"Content-Type":  {"application/json"},
		"Host":          {"Terminal.Example:443"},
	}
	anonymous := service.Clone()
	anonymous.Del("Authorization")
	postTerminalTicket(t, server, body, anonymous, http.StatusUnauthorized)

	for _, tc := range []struct {
		name    string
		origins []string
		body    string
		status  int
	}{
		{"browser request", []string{clientOrigin}, body, http.StatusForbidden},
		{"empty Origin header", []string{""}, body, http.StatusForbidden},
		{"multiple Origin headers", []string{clientOrigin, clientOrigin}, body, http.StatusForbidden},
		{"null Origin header", []string{"null"}, body, http.StatusForbidden},
		{"unregistered origin", nil, `{"origin":"https://unlisted.example"}`, http.StatusForbidden},
		{"wrong origin port", nil, `{"origin":"https://other.example"}`, http.StatusForbidden},
		{"multiple origins in string", nil, `{"origin":"https://console.example,https://other.example:8443"}`, http.StatusForbidden},
		{"no body", nil, "", http.StatusBadRequest},
		{"null JSON origin", nil, `{"origin":null}`, http.StatusBadRequest},
		{"duplicate JSON origin", nil, `{"origin":"https://unlisted.example","origin":"https://console.example"}`, http.StatusBadRequest},
		{"multiple JSON values", nil, body + " {}", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := service.Clone()
			headers["Origin"] = tc.origins
			postTerminalTicket(t, server, tc.body, headers, tc.status)
		})
	}

	ticket := postTerminalTicket(t, server, body, service, http.StatusOK)
	protocols := []string{"webshell", ticket}
	dialTerminal(t, server, http.Header{"Host": {registeredHost}}, protocols, http.StatusUnauthorized)
	dialTerminal(t, server, http.Header{
		"Host":   {registeredHost},
		"Origin": {clientOrigin, clientOrigin},
	}, protocols, http.StatusUnauthorized)
	dialTerminal(t, server, http.Header{
		"Host":   {registeredHost},
		"Origin": {"https://other.example:8443"},
	}, protocols, http.StatusUnauthorized)

	for _, wrongHost := range []string{"alias.example", registeredHost + ":8443"} {
		dialTerminal(t, server, http.Header{
			"Host":             {wrongHost},
			"Origin":           {clientOrigin},
			"X-Forwarded-Host": {registeredHost},
		}, protocols, http.StatusUnauthorized)
	}
	browser := http.Header{"Host": {registeredHost}, "Origin": {clientOrigin}}
	dialTerminal(t, server, browser, protocols, http.StatusSwitchingProtocols)
	dialTerminal(t, server, browser, protocols, http.StatusUnauthorized)
}

func TestInvalidTerminalOriginsRejectRouteSetup(t *testing.T) {
	if err := setupRoutes(http.NewServeMux(), testPrefix, "https://console.example,https://other.example/"); err == nil {
		t.Fatal("invalid configured origin was accepted")
	}
}

func postTerminalTicket(t *testing.T, server *httptest.Server, body string, headers http.Header, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, server.URL+testPrefix+"terminal-ticket", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = headers.Clone()
	req.Host = req.Header.Get("Host")
	req.Header.Del("Host")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("ticket endpoint returned %s, want %d", resp.Status, wantStatus)
	}
	if wantStatus != http.StatusOK {
		return ""
	}
	var result struct{ Ticket string }
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || result.Ticket == "" ||
		resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid ticket response: %v", err)
	}
	return result.Ticket
}

func dialTerminal(t *testing.T, server *httptest.Server, headers http.Header, protocols []string, wantStatus int) {
	t.Helper()
	dialer := websocket.Dialer{
		TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig,
		Subprotocols:    protocols,
	}
	wsURL := "wss://" + strings.TrimPrefix(server.URL, "https://") + testPrefix + "ws"
	conn, resp, err := dialer.Dial(wsURL, headers)
	if conn != nil {
		defer conn.Close()
	}
	if resp != nil {
		defer resp.Body.Close()
	}
	if wantStatus == http.StatusSwitchingProtocols {
		if err != nil {
			t.Fatal(err)
		}
		if len(protocols) != 0 && conn.Subprotocol() != "webshell" {
			t.Fatal("WebSocket did not select only the webshell subprotocol")
		}
		return
	}
	if err == nil || resp == nil || resp.StatusCode != wantStatus {
		t.Fatalf("WebSocket status did not match %d: %v", wantStatus, err)
	}
}
