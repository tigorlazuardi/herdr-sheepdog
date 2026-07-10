package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync/atomic"
	"time"
)

type Client struct {
	SocketPath string
	Dialer     func(ctx context.Context, network, address string) (net.Conn, error)
	Backoff    Backoff

	nextID uint64
}

type Backoff struct {
	Initial time.Duration
	Max     time.Duration
}

func (b Backoff) initial() time.Duration {
	if b.Initial <= 0 {
		return 10 * time.Millisecond
	}
	return b.Initial
}

func (b Backoff) max() time.Duration {
	if b.Max <= 0 {
		return 200 * time.Millisecond
	}
	return b.Max
}

func (b Backoff) next(current time.Duration) time.Duration {
	if current <= 0 {
		return b.initial()
	}
	current *= 2
	if max := b.max(); current > max {
		return max
	}
	return current
}

func NewClient(socketPath string) *Client {
	return &Client{SocketPath: socketPath}
}

func (c *Client) Call(ctx context.Context, method Method, params any, result any) error {
	if err := method.Validate("method"); err != nil {
		return err
	}
	if validator, ok := params.(interface{ Validate() error }); ok {
		if err := validator.Validate(); err != nil {
			return err
		}
	}

	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	request := Request{
		ID:     c.nextRequestID(),
		Method: method,
		Params: params,
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return fmt.Errorf("write request frame: %w", err)
	}

	frame, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read response frame: %w", err)
	}
	var response responseFrame
	if err := json.Unmarshal(frame, &response); err != nil {
		return fmt.Errorf("%w: decode response frame: %w", ErrProtocol, err)
	}
	if response.ID != request.ID {
		return fmt.Errorf("%w: response id %q does not match request id %q", ErrProtocol, response.ID, request.ID)
	}
	if response.Error != nil {
		return response.Error
	}
	if result == nil || len(response.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(response.Result, result); err != nil {
		return fmt.Errorf("decode response result: %w", err)
	}
	if validator, ok := result.(interface{ Validate() error }); ok {
		if err := validator.Validate(); err != nil {
			return err
		}
	}
	return nil
}

type Subscription struct {
	Events <-chan Event
	Errors <-chan error
}

func (c *Client) Subscribe(ctx context.Context, method Method, params SubscribeParams) *Subscription {
	events := make(chan Event)
	errs := make(chan error, 1)
	params.Sessions = NormalizeSessions(params.Sessions)
	go c.subscribeLoop(ctx, method, params, events, errs)
	return &Subscription{Events: events, Errors: errs}
}

func (c *Client) subscribeLoop(ctx context.Context, method Method, params SubscribeParams, events chan<- Event, errs chan<- error) {
	defer close(events)
	defer close(errs)

	backoff := time.Duration(0)
	first := true
	for {
		if ctx.Err() != nil {
			return
		}
		if !first {
			var snapshot SessionSnapshot
			if err := c.Call(ctx, MethodSessionSnapshot, NewSessionSnapshotParams(params.Sessions), &snapshot); err != nil {
				if !sendError(ctx, errs, fmt.Errorf("resnapshot before resubscribe: %w", err)) {
					return
				}
			}
		}
		first = false

		err := c.runSubscription(ctx, method, params, events)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !sendError(ctx, errs, err) {
				return
			}
		}
		backoff = c.Backoff.next(backoff)
		if !sleepContext(ctx, backoff) {
			return
		}
	}
}

func (c *Client) runSubscription(ctx context.Context, method Method, params SubscribeParams, events chan<- Event) error {
	if err := method.Validate("method"); err != nil {
		return err
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	request := Request{ID: c.nextRequestID(), Method: method, Params: params}
	payload, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("marshal subscribe request: %w", err)
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return fmt.Errorf("write subscribe frame: %w", err)
	}

	reader := bufio.NewReader(conn)
	for {
		frame, err := reader.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("read subscription frame: %w", err)
		}
		var event Event
		if err := json.Unmarshal(frame, &event); err != nil {
			return fmt.Errorf("%w: decode subscription frame: %w", ErrProtocol, err)
		}
		if err := event.Validate(); err != nil {
			return err
		}
		select {
		case events <- event:
		case <-ctx.Done():
			return nil
		}
	}
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	if c.SocketPath == "" {
		return nil, fmt.Errorf("socket path is required")
	}
	if c.Dialer != nil {
		conn, err := c.Dialer(ctx, "unix", c.SocketPath)
		if err != nil {
			return nil, fmt.Errorf("dial herdr unix socket: %w", err)
		}
		return conn, nil
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("dial herdr unix socket: %w", err)
	}
	return conn, nil
}

func (c *Client) nextRequestID() string {
	id := atomic.AddUint64(&c.nextID, 1)
	return fmt.Sprintf("sheepdog-%d", id)
}

func sendError(ctx context.Context, errs chan<- error, err error) bool {
	select {
	case errs <- err:
		return true
	case <-ctx.Done():
		return false
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
