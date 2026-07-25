// Copyright (c) 2026 T Kalus.

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"tkalus.dev/mostly-harmless/httpunix"
)

const (
	serverAttempts = 20
	retryDelay     = 25 * time.Millisecond
)

func main() {
	err := run()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tempDir, err := os.MkdirTemp("/tmp", "httpunix-example-")
	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}

	defer os.RemoveAll(tempDir)

	socketPath := filepath.Join(tempDir, "httpunix.sock")
	serverDone := make(chan error, 1)

	go func() {
		handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(w, "hello from unix socket")
		})

		serverDone <- httpunix.ListenAndServe(ctx, "unix:"+socketPath, handler)
	}()

	// NewClient wires an HTTP client to the Unix socket and returns the URL location name.
	client, location := httpunix.NewClient(socketPath)

	// URL builds the http+unix://LOCATION/PATH request URL for that client.
	resp, err := getWithRetry(ctx, client, httpunix.URL(location, "/hello"))
	if err != nil {
		return err
	}

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}

	_, err = os.Stdout.Write(body)
	if err != nil {
		return fmt.Errorf("write response body: %w", err)
	}

	cancel()
	<-serverDone

	return nil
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
