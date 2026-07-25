// Copyright (c) 2013-2015 Tommi Virtanen.
// Copyright (c) 2019 Tamás Gulácsi.
// Copyright (c) 2026 T Kalus.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

// Package httpunix provides client and server helpers for HTTP over Unix
// domain sockets.
//
// Unix sockets are useful for same-host service connections where filesystem
// permissions are a simpler security boundary than TCP ports.
//
// The easiest client setup is NewClient:
//
//	client, location := httpunix.NewClient("/tmp/example.sock")
//	req, err := http.NewRequestWithContext(ctx, http.MethodGet, httpunix.URL(location, "/hello"), nil)
//	if err != nil {
//		return err
//	}
//	resp, err := client.Do(req)
//
// Servers use ListenAndServe with a Unix socket address and any http.Handler,
// including *http.ServeMux.
//
// URLs use the form http+unix://LOCATION/PATH. LOCATION is a symbolic name
// mapped to a Unix socket path by NewClient, NewTransport, GetLocation, or
// RegisterLocation. The request path follows normal HTTP URL path rules.
package httpunix

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Scheme is the URL scheme used for HTTP over Unix domain sockets.
const Scheme = "http+unix"

const (
	// DefaultDialTimeout is the default maximum time to connect to the Unix socket.
	DefaultDialTimeout = 5 * time.Second

	// DefaultRequestTimeout is the default maximum time to write the HTTP request.
	DefaultRequestTimeout = 5 * time.Second

	// DefaultResponseHeaderTimeout is the default maximum time to wait for response headers.
	DefaultResponseHeaderTimeout = 5 * time.Second
)

var (
	// ErrNilRequestURL reports a request without a URL.
	ErrNilRequestURL = errors.New("http+unix: nil Request.URL")

	// ErrNoRequestHost reports an http+unix URL without a location host.
	ErrNoRequestHost = errors.New("http+unix: no Host in request URL")

	// ErrUnsupportedScheme reports a request URL that does not use Scheme.
	ErrUnsupportedScheme = errors.New("unsupported protocol scheme")

	// ErrUnknownLocation reports an http+unix location not registered on a Transport.
	ErrUnknownLocation = errors.New("unknown location")
)

// Transport is an http.RoundTripper that connects requests to Unix domain sockets.
//
// A Transport maps each http+unix URL host to a Unix socket path. Use
// NewTransport for the common case, GetLocation to derive a location from a
// socket path, or RegisterLocation to choose a stable location name yourself.
type Transport struct {
	// map a URL "hostname" to a Unix domain socket path
	loc     map[string]string
	path    map[string]string // reverse of loc
	scratch []byte

	// DialTimeout is the maximum time to connect to the Unix socket.
	DialTimeout time.Duration
	// RequestTimeout is the maximum time to write the HTTP request.
	RequestTimeout time.Duration
	// ResponseHeaderTimeout is the maximum time to wait for response headers.
	ResponseHeaderTimeout time.Duration

	mu sync.RWMutex
}

// NewTransport creates a Transport with default timeouts and registers socketPath.
//
// The returned location is suitable for URL.
func NewTransport(socketPath string) (*Transport, string) {
	transport := new(Transport)
	transport.DialTimeout = DefaultDialTimeout
	transport.RequestTimeout = DefaultRequestTimeout
	transport.ResponseHeaderTimeout = DefaultResponseHeaderTimeout

	location := transport.GetLocation(socketPath)

	return transport, location
}

// NewClient creates an HTTP client using a Transport registered for socketPath.
//
// The returned location is suitable for URL.
func NewClient(socketPath string) (*http.Client, string) {
	transport, location := NewTransport(socketPath)
	client := &http.Client{Transport: transport}

	return client, location
}

// URL returns an http+unix URL for location and path.
//
// If path is empty or does not start with a slash, URL adds one.
func URL(location string, path string) string {
	if path == "" || path[0] != '/' {
		path = "/" + path
	}

	return Scheme + "://" + location + path
}

// RegisterLocation maps a URL location to a Unix socket filesystem path.
//
// Calling RegisterLocation twice for the same location is a
// programmer error, and causes a panic.
func (t *Transport) RegisterLocation(loc string, path string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.loc == nil {
		t.loc = make(map[string]string)
		t.path = make(map[string]string)
	}

	if _, exists := t.loc[loc]; exists {
		panic("location " + loc + " already registered")
	}

	t.loc[loc], t.path[path] = path, loc
}

// GetLocation returns the registered location name for path.
//
// If path has not already been registered, GetLocation registers it using a
// generated base64 URL-encoded location name.
func (t *Transport) GetLocation(path string) string {
	t.mu.RLock()
	loc := t.path[path]
	t.mu.RUnlock()

	if loc != "" {
		return loc
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.loc == nil {
		t.loc = make(map[string]string)
		t.path = make(map[string]string)
	}

	if loc = t.path[path]; loc != "" {
		return loc
	}

	n := base64.URLEncoding.EncodedLen(len(path))
	if cap(t.scratch) >= n {
		t.scratch = t.scratch[:n]
	} else {
		t.scratch = make([]byte, n)
	}

	base64.URLEncoding.Encode(t.scratch, []byte(path))
	loc = string(t.scratch)

	if _, exists := t.loc[loc]; exists {
		panic("location " + loc + " already registered")
	}

	t.loc[loc], t.path[path] = path, loc

	return loc
}

var _ http.RoundTripper = (*Transport)(nil)

// RoundTrip executes a single HTTP transaction over a Unix socket.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	path, err := t.socketPath(req)
	if err != nil {
		return nil, err
	}

	conn, err := t.dial(req, path)
	if err != nil {
		return nil, err
	}

	return t.roundTrip(req, conn)
}

func (t *Transport) socketPath(req *http.Request) (string, error) {
	if req.URL == nil {
		return "", ErrNilRequestURL
	}

	if req.URL.Scheme != Scheme {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedScheme, req.URL.Scheme)
	}

	if req.URL.Host == "" {
		return "", ErrNoRequestHost
	}

	t.mu.RLock()
	path, ok := t.loc[req.URL.Host]
	t.mu.RUnlock()

	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownLocation, req.URL.Host)
	}

	return path, nil
}

func (t *Transport) dial(req *http.Request, path string) (net.Conn, error) {
	err := req.Context().Err()
	if err != nil {
		return nil, fmt.Errorf("request context: %w", err)
	}

	deadline, _ := req.Context().Deadline()
	timeout := t.DialTimeout

	if !deadline.IsZero() {
		if deadlineTimeout := time.Until(deadline); deadlineTimeout < timeout {
			timeout = deadlineTimeout
		}
	}

	dialer := net.Dialer{Timeout: timeout}

	conn, err := dialer.DialContext(req.Context(), "unix", path)
	if err != nil {
		return nil, fmt.Errorf("dial unix socket %q: %w", path, err)
	}

	return conn, nil
}

func (t *Transport) roundTrip(req *http.Request, conn net.Conn) (*http.Response, error) {
	closeConn := true

	defer func() {
		if closeConn {
			_ = conn.Close()
		}
	}()

	reader := bufio.NewReader(conn)
	deadline, _ := req.Context().Deadline()
	writeDeadline := shorterDeadline(deadline, t.RequestTimeout)

	if !writeDeadline.IsZero() {
		err := conn.SetWriteDeadline(writeDeadline)
		if err != nil {
			return nil, fmt.Errorf("set write deadline: %w", err)
		}
	}

	err := req.Write(conn)
	if err != nil {
		return nil, fmt.Errorf("write request: %w", err)
	}

	readDeadline := shorterDeadline(deadline, t.ResponseHeaderTimeout)

	if !readDeadline.IsZero() {
		err := conn.SetReadDeadline(readDeadline)
		if err != nil {
			return nil, fmt.Errorf("set read deadline: %w", err)
		}
	}

	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	resp.Body = closeReadCloser{ReadCloser: resp.Body, close: conn.Close}
	closeConn = false

	return resp, nil
}

func shorterDeadline(deadline time.Time, timeout time.Duration) time.Time {
	if timeout <= 0 {
		return deadline
	}

	timeoutDeadline := time.Now().Add(timeout)
	if deadline.IsZero() || timeoutDeadline.Before(deadline) {
		return timeoutDeadline
	}

	return deadline
}

type closeReadCloser struct {
	io.ReadCloser

	close func() error
}

func (c closeReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if closeErr := c.close(); err == nil {
		err = closeErr
	}

	return err
}
