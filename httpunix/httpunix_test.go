// Copyright (c) 2026 T Kalus.

package httpunix_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tkalus.dev/mostly-harmless/httpunix"
)

const (
	testWorkers       = 50
	serverAttempts    = 40
	retryDelay        = 25 * time.Millisecond
	testTimeout       = time.Second
	unixSocketMessage = "hello"
)

func TestRoundTripRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		req  *http.Request
		want string
	}{
		{
			name: "nil URL",
			req:  requestWithoutURL(),
			want: "http+unix: nil Request.URL",
		},
		{
			name: "unsupported scheme",
			req:  mustRequest(t, "http://example.test/"),
			want: "unsupported protocol scheme: http",
		},
		{
			name: "empty host",
			req:  mustRequest(t, "http+unix:///hello"),
			want: "http+unix: no Host in request URL",
		},
		{
			name: "unknown location",
			req:  mustRequest(t, "http+unix://missing/hello"),
			want: "unknown location: missing",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			resp, err := new(httpunix.Transport).RoundTrip(testCase.req)
			if resp != nil {
				require.NoError(t, resp.Body.Close())
			}

			require.EqualError(t, err, testCase.want)
		})
	}
}

func TestRegisterLocationPanicsOnDuplicateLocation(t *testing.T) {
	t.Parallel()

	transport := new(httpunix.Transport)
	transport.RegisterLocation("app", testSocketPath(t))

	require.Panics(t, func() {
		transport.RegisterLocation("app", testSocketPath(t))
	})
}

func TestGetLocationRegistersStableLocation(t *testing.T) {
	t.Parallel()

	transport := new(httpunix.Transport)
	path := testSocketPath(t)
	location := transport.GetLocation(path)

	require.NotEmpty(t, location)
	assert.Equal(t, location, transport.GetLocation(path))
}

func TestGetLocationConcurrent(t *testing.T) {
	t.Parallel()

	transport := new(httpunix.Transport)
	socketPath := testSocketPath(t)
	locations := make(chan string, testWorkers)

	var waitGroup sync.WaitGroup

	for range testWorkers {
		waitGroup.Add(1)

		go func() {
			defer waitGroup.Done()

			locations <- transport.GetLocation(socketPath)
		}()
	}

	waitGroup.Wait()
	close(locations)

	var want string
	for got := range locations {
		if want == "" {
			want = got

			continue
		}

		assert.Equal(t, want, got)
	}
}

func TestNewTransportRegistersSocketPathWithDefaultTimeouts(t *testing.T) {
	t.Parallel()

	socketPath := testSocketPath(t)
	transport, location := httpunix.NewTransport(socketPath)

	require.NotNil(t, transport)
	require.NotEmpty(t, location)
	assert.Equal(t, httpunix.DefaultDialTimeout, transport.DialTimeout)
	assert.Equal(t, httpunix.DefaultRequestTimeout, transport.RequestTimeout)
	assert.Equal(t, httpunix.DefaultResponseHeaderTimeout, transport.ResponseHeaderTimeout)
	assert.Equal(t, location, transport.GetLocation(socketPath))
}

func TestNewClientUsesRegisteredTransport(t *testing.T) {
	t.Parallel()

	socketPath := testSocketPath(t)
	client, location := httpunix.NewClient(socketPath)

	require.NotNil(t, client)
	require.NotEmpty(t, location)

	transport, ok := client.Transport.(*httpunix.Transport)
	require.True(t, ok)
	assert.Equal(t, location, transport.GetLocation(socketPath))
}

func TestURL(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "http+unix://app/hello", httpunix.URL("app", "/hello"))
	assert.Equal(t, "http+unix://app/hello", httpunix.URL("app", "hello"))
	assert.Equal(t, "http+unix://app/", httpunix.URL("app", ""))
}

func TestClientServerOverUnixSocket(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	socketPath := testSocketPath(t)
	serverDone := make(chan error, 1)

	go func() {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/hello", r.URL.Path)

			_, _ = io.WriteString(w, unixSocketMessage)
		})

		serverDone <- httpunix.ListenAndServe(ctx, "unix:"+socketPath, handler)
	}()

	client, location := httpunix.NewClient(socketPath)

	resp, err := getWithRetry(ctx, client, httpunix.URL(location, "/hello"))
	require.NoError(t, err)

	defer func() {
		require.NoError(t, resp.Body.Close())
	}()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, unixSocketMessage, string(body))

	cancel()

	select {
	case err := <-serverDone:
		assert.False(t, unexpectedServerError(err), "server error = %v", err)
	case <-time.After(testTimeout):
		t.Fatal("server did not stop")
	}
}

func getWithRetry(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	var resp *http.Response

	var err error

	for range serverAttempts {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if reqErr != nil {
			return nil, fmt.Errorf("new request: %w", reqErr)
		}

		resp, err = client.Do(req)
		if err == nil {
			return resp, nil
		}

		time.Sleep(retryDelay)
	}

	return nil, fmt.Errorf("do request: %w", err)
}

func unexpectedServerError(err error) bool {
	return err != nil &&
		!errors.Is(err, http.ErrServerClosed) &&
		!strings.Contains(err.Error(), "use of closed network connection")
}

func mustRequest(t *testing.T, rawURL string) *http.Request {
	t.Helper()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
	require.NoError(t, err)

	return req
}

func testSocketPath(t *testing.T) string {
	t.Helper()

	//nolint:usetesting // t.TempDir can exceed Darwin's Unix socket path length limit.
	tempDir, err := os.MkdirTemp("/tmp", "httpunix-test-")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, os.RemoveAll(tempDir))
	})

	return filepath.Join(tempDir, "httpunix.sock")
}

func requestWithoutURL() *http.Request {
	req := mustRequestForHelper("http://example.test/")
	req.URL = nil

	return req
}

func mustRequestForHelper(rawURL string) *http.Request {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
	if err != nil {
		panic(err)
	}

	return req
}
