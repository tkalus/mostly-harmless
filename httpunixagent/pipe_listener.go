package httpunixagent

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

type pipeListener struct {
	connections chan net.Conn
	done        chan struct{}
	closeOnce   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		connections: make(chan net.Conn),
		done:        make(chan struct{}),
		closeOnce:   sync.Once{},
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case connection := <-l.connections:
		return connection, nil

	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.closeOnce.Do(func() {
		close(l.done)
	})

	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return pipeAddr("httpunixagent")
}

func (l *pipeListener) DialContext(ctx context.Context) (net.Conn, error) {
	client, server := net.Pipe()

	select {
	case l.connections <- server:
		return client, nil

	case <-ctx.Done():
		_ = client.Close()
		_ = server.Close()

		return nil, fmt.Errorf("dial pipe connection: %w", ctx.Err())

	case <-l.done:
		_ = client.Close()
		_ = server.Close()

		return nil, net.ErrClosed
	}
}

type pipeAddr string

func (a pipeAddr) Network() string {
	return "pipe"
}

func (a pipeAddr) String() string {
	return string(a)
}

func (a pipeAddr) Deadline() (time.Time, bool) {
	return time.Time{}, false
}
