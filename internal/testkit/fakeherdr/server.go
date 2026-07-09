package fakeherdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

type Handler func(*Connection, json.RawMessage) error

type Server struct {
	listener net.Listener
	path     string
	handler  Handler

	nextID int64

	connections chan *Connection
	errors      chan error

	mu     sync.Mutex
	closed bool
	conns  map[int64]*Connection
	wg     sync.WaitGroup
}

type Connection struct {
	ID int64

	server *Server
	conn   net.Conn
	writeM sync.Mutex
	close  sync.Once
}

func Start(handler Handler) (*Server, error) {
	dir, err := os.MkdirTemp("", "fakeherdr-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	path := filepath.Join(dir, "herdr.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		cleanupDir(dir)
		return nil, fmt.Errorf("listen on unix socket: %w", err)
	}

	s := &Server{
		listener:    listener,
		path:        path,
		handler:     handler,
		connections: make(chan *Connection, 16),
		errors:      make(chan error, 16),
		conns:       make(map[int64]*Connection),
	}

	s.wg.Add(1)
	go s.acceptLoop(dir)

	return s, nil
}

func (s *Server) SocketPath() string {
	return s.path
}

func (s *Server) WaitForConnection(ctx context.Context) (*Connection, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case conn := <-s.connections:
		return conn, nil
	}
}

func (s *Server) WaitForError(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-s.errors:
		return err
	}
}

func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conns := make([]*Connection, 0, len(s.conns))
	for _, conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()

	for _, conn := range conns {
		_ = conn.Close()
	}

	err := s.listener.Close()
	s.wg.Wait()
	return err
}

func (c *Connection) SendJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal frame: %w", err)
	}
	return c.SendRaw(payload)
}

func (c *Connection) SendRaw(frame []byte) error {
	c.writeM.Lock()
	defer c.writeM.Unlock()

	_, err := c.conn.Write(append(append([]byte{}, frame...), '\n'))
	if err != nil {
		return fmt.Errorf("write frame: %w", err)
	}
	return nil
}

func (c *Connection) Close() error {
	var err error
	c.close.Do(func() {
		err = c.conn.Close()
		c.server.dropConnection(c.ID)
	})
	return err
}

func (s *Server) acceptLoop(dir string) {
	defer s.wg.Done()
	defer cleanupDir(dir)

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if s.isClosed() || errors.Is(err, net.ErrClosed) {
				return
			}
			s.reportError(fmt.Errorf("accept connection: %w", err))
			return
		}

		client := &Connection{
			ID:     atomic.AddInt64(&s.nextID, 1),
			server: s,
			conn:   conn,
		}

		s.mu.Lock()
		s.conns[client.ID] = client
		s.mu.Unlock()

		select {
		case s.connections <- client:
		default:
		}

		s.wg.Add(1)
		go s.serveConnection(client)
	}
}

func (s *Server) serveConnection(conn *Connection) {
	defer s.wg.Done()
	defer closeConnection(conn)

	reader := bufio.NewReader(conn.conn)
	for {
		frame, err := reader.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(frame) > 0 {
					s.reportError(fmt.Errorf("read frame on connection %d: %w", conn.ID, io.ErrUnexpectedEOF))
				}
				return
			}
			s.reportError(fmt.Errorf("read frame on connection %d: %w", conn.ID, err))
			return
		}

		payload := json.RawMessage(bytesTrimSpace(frame))
		if len(payload) == 0 {
			continue
		}

		if !json.Valid(payload) {
			s.reportError(fmt.Errorf("invalid json on connection %d", conn.ID))
			return
		}

		if s.handler == nil {
			continue
		}
		if err := s.handler(conn, payload); err != nil {
			s.reportError(fmt.Errorf("handle frame on connection %d: %w", conn.ID, err))
			return
		}
	}
}

func (s *Server) dropConnection(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, id)
}

func (s *Server) reportError(err error) {
	select {
	case s.errors <- err:
	default:
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func bytesTrimSpace(frame []byte) []byte {
	for len(frame) > 0 && (frame[len(frame)-1] == '\n' || frame[len(frame)-1] == '\r' || frame[len(frame)-1] == ' ' || frame[len(frame)-1] == '\t') {
		frame = frame[:len(frame)-1]
	}
	for len(frame) > 0 && (frame[0] == ' ' || frame[0] == '\t' || frame[0] == '\r' || frame[0] == '\n') {
		frame = frame[1:]
	}
	return frame
}

func cleanupDir(path string) {
	_ = os.RemoveAll(path)
}

func closeConnection(conn *Connection) {
	_ = conn.Close()
}
