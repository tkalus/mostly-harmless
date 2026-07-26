package httpunixagent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"tkalus.dev/mostly-harmless/httpunixagent"
)

func TestNewAttachedServesRequests(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]bool{"ok": true})
	})

	agent, err := httpunixagent.NewAttached(httpunixagent.AttachedConfig{
		Handler:      mux,
		StartTimeout: 0,
		ProbePath:    "",
	})
	if err != nil {
		t.Fatalf("NewAttached() error = %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()

		err := agent.Close(ctx)
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = agent.Ensure(ctx)
	if err != nil {
		t.Fatalf("Ensure() error = %v", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, agent.URL("/hello"), nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}

	response, err := agent.Client().Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want %d", response.StatusCode, http.StatusOK)
	}
}

func TestNewAttachedRejectsNilHandler(t *testing.T) {
	t.Parallel()

	_, err := httpunixagent.NewAttached(httpunixagent.AttachedConfig{
		Handler:      nil,
		StartTimeout: 0,
		ProbePath:    "",
	})
	if err == nil {
		t.Fatal("NewAttached() error = nil, want non-nil")
	}
}

func TestAttachedCloseStopsClient(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})

	agent, err := httpunixagent.NewAttached(httpunixagent.AttachedConfig{
		Handler:      mux,
		StartTimeout: 0,
		ProbePath:    "",
	})
	if err != nil {
		t.Fatalf("NewAttached() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = agent.Close(ctx)
	if err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, agent.URL("/healthz"), nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}

	response, err := agent.Client().Do(request)
	if response != nil {
		_ = response.Body.Close()
	}

	if err == nil {
		t.Fatal("Do() error = nil, want non-nil")
	}
}
