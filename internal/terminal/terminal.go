package terminal

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

const maxTerminalDimension = 4096

// TerminalSession represents a WebSocket terminal session
type TerminalSession struct {
	conn *websocket.Conn
	cmd  *exec.Cmd
	pty  *os.File
}

// handleWebSocket handles WebSocket connections for the terminal
func (tickets *Tickets) WebSocket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !tickets.authorize(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// The request's Origin has already been checked against the consumed ticket.
	upgrader := websocket.Upgrader{
		CheckOrigin:  func(*http.Request) bool { return true },
		Subprotocols: []string{"webshell"},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("Failed to upgrade connection: %v", err)
		return
	}
	defer conn.Close()

	// Create a new terminal session
	session := &TerminalSession{
		conn: conn,
	}

	// Start the shell process
	if err := session.startShell(); err != nil {
		log.Printf("Failed to start shell: %v", err)
		conn.WriteMessage(websocket.TextMessage, []byte("Error: Failed to start shell\r\n"))
		return
	}
	// Handle terminal session
	session.handle()
}

// startShell starts a new shell process with PTY
func (ts *TerminalSession) startShell() error {
	// Start bash shell with proper environment
	ts.cmd = exec.Command("bash")

	// Set environment variables for proper terminal support
	ts.cmd.Env = append(os.Environ(),
		"TERM=xterm",
		"TERMINFO=/usr/share/terminfo",
	)

	// Create PTY
	ptyFile, err := pty.Start(ts.cmd)
	if err != nil {
		return err
	}
	ts.pty = ptyFile

	log.Printf("PTY created, waiting for client to set size")

	return nil
}

// handle manages the WebSocket communication
func (ts *TerminalSession) handle() {
	// Channel to signal when the command is done
	done := make(chan struct{}, 2)

	// Read from PTY and send to WebSocket
	go func() {
		buffer := make([]byte, 1024)
		for {
			n, err := ts.pty.Read(buffer)
			if err != nil {
				if err != io.EOF {
					log.Printf("Error reading from PTY: %v", err)
				}
				break
			}
			if n > 0 {
				err = ts.conn.WriteMessage(websocket.TextMessage, buffer[:n])
				if err != nil {
					log.Printf("Error writing to WebSocket: %v", err)
					break
				}
			}
		}
		done <- struct{}{}
	}()

	// Read from WebSocket and write to PTY
	go func() {
		for {
			_, message, err := ts.conn.ReadMessage()
			if err != nil {
				if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
					log.Printf("WebSocket error: %v", err)
				}
				break
			}

			if err := ts.handleInput(message); err != nil {
				log.Printf("Error writing to PTY: %v", err)
				break
			}
		}
		done <- struct{}{}
	}()

	<-done
	// Closing both endpoints releases the other goroutine when the client or
	// shell disconnects first.
	ts.conn.Close()
	ts.pty.Close()
	ts.cmd.Process.Kill()
	<-done
	ts.cmd.Wait()
}

func (ts *TerminalSession) handleInput(message []byte) error {
	if len(message) > 0 && message[0] == '{' {
		var resize struct {
			Type string `json:"type"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		err := json.Unmarshal(message, &resize)
		if resize.Type == "resize" {
			if err == nil && resize.Cols >= 1 && resize.Cols <= maxTerminalDimension &&
				resize.Rows >= 1 && resize.Rows <= maxTerminalDimension {
				if err := pty.Setsize(ts.pty, &pty.Winsize{
					Rows: uint16(resize.Rows),
					Cols: uint16(resize.Cols),
				}); err != nil {
					log.Printf("Error resizing PTY: %v", err)
				}
			}
			return nil
		}
	}
	_, err := ts.pty.Write(message)
	return err
}
