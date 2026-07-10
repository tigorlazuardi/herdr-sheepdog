package fakeherdr

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestServerHandlesRequestResponse(t *testing.T) {
	t.Parallel()

	server, err := Start(func(conn *Connection, payload json.RawMessage) error {
		var request map[string]any
		if err := json.Unmarshal(payload, &request); err != nil {
			return err
		}
		return conn.SendJSON(map[string]any{
			"ok":      true,
			"echo":    request["message"],
			"conn_id": conn.ID,
		})
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	defer closeServer(t, server)

	conn := dial(t, server.SocketPath())
	defer closeNetConn(t, conn)

	if _, err := conn.Write([]byte("{\"message\":\"ping\"}\n")); err != nil {
		t.Fatalf("Write returned error: %v", err)
	}

	line := readLine(t, conn)
	var response map[string]any
	if err := json.Unmarshal([]byte(line), &response); err != nil {
		t.Fatalf("Unmarshal returned error: %v", err)
	}
	if got := response["echo"]; got != "ping" {
		t.Fatalf("echo = %#v, want %q", got, "ping")
	}
	if got := response["ok"]; got != true {
		t.Fatalf("ok = %#v, want true", got)
	}
}

func TestServerPushesAsyncMessages(t *testing.T) {
	t.Parallel()

	server, err := Start(func(conn *Connection, payload json.RawMessage) error {
		return nil
	})
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	defer closeServer(t, server)

	clientConn := dial(t, server.SocketPath())
	defer closeNetConn(t, clientConn)

	if _, err := clientConn.Write([]byte("{\"subscribe\":true}\n")); err != nil {
		t.Fatalf("Write returned error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	serverConn, err := server.WaitForConnection(ctx)
	if err != nil {
		t.Fatalf("WaitForConnection returned error: %v", err)
	}
	if err := serverConn.SendJSON(map[string]any{"event": "session.snapshot"}); err != nil {
		t.Fatalf("SendJSON returned error: %v", err)
	}

	if got := readLine(t, clientConn); got != `{"event":"session.snapshot"}` {
		t.Fatalf("line = %q, want session.snapshot event", got)
	}
}

func TestServerReportsReadErrors(t *testing.T) {
	t.Parallel()

	server, err := Start(nil)
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	defer closeServer(t, server)

	conn := dial(t, server.SocketPath())
	if _, err := conn.Write([]byte("{\"broken\":true}")); err != nil {
		t.Fatalf("Write returned error: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = server.WaitForError(ctx)
	if err == nil {
		t.Fatal("WaitForError returned nil, want error")
	}
	if !strings.Contains(err.Error(), "unexpected EOF") {
		t.Fatalf("error = %v, want unexpected EOF", err)
	}
}

func dial(t *testing.T, socketPath string) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("Dial returned error: %v", err)
	}
	return conn
}

func readLine(t *testing.T, conn net.Conn) string {
	t.Helper()
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString returned error: %v", err)
	}
	return strings.TrimSpace(line)
}

func closeServer(t *testing.T, server *Server) {
	t.Helper()
	if err := server.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
}

func closeNetConn(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
}
