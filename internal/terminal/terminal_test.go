package terminal

import (
	"bufio"
	"errors"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestResizePreservesPendingPTYInput(t *testing.T) {
	master, slave, err := pty.Open()
	if errors.Is(err, pty.ErrUnsupported) {
		t.Skip("PTY is unavailable on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	defer master.Close()

	session := &TerminalSession{pty: master}
	for _, input := range []string{
		"partial ",
		`{"type":"resize","cols":4096,"rows":1}`,
		`{"type":"resize","cols":4097,"rows":1}`,
		`{"type":"resize","cols":4096,"rows":0}`,
		`{"type":"resize","cols":0,"rows":1}`,
		`{"type":"resize","cols":4096,"rows":4097}`,
		`{"cols":"invalid","rows":1,"type":"resize"}`,
		"{remaining input}\n",
	} {
		if err := session.handleInput([]byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	size, err := pty.GetsizeFull(slave)
	if err != nil {
		t.Fatal(err)
	}
	if size.Cols != 4096 || size.Rows != 1 {
		t.Fatalf("PTY size = %dx%d, want 4096x1", size.Cols, size.Rows)
	}

	type lineResult struct {
		line string
		err  error
	}
	result := make(chan lineResult, 1)
	go func() {
		line, err := bufio.NewReader(slave).ReadString('\n')
		result <- lineResult{line, err}
	}()
	select {
	case got := <-result:
		if got.err != nil || got.line != "partial {remaining input}\n" {
			t.Fatalf("PTY received %q (%v), want the original input line", got.line, got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out reading the original input line from the PTY")
	}
}
