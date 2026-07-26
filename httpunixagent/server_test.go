package httpunixagent_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"tkalus.dev/mostly-harmless/httpunixagent"
)

func TestServeBackgroundServesAndCleansRuntimeFiles(t *testing.T) {
	t.Parallel()

	directory := shortSocketTempDir(t)
	socketPath := filepath.Join(directory, "run", "server.sock")
	pidFilePath := filepath.Join(directory, "run", "server.pid")
	stopServer, serverDone := startBackgroundTestServer(t, socketPath, pidFilePath)

	agent, err := httpunixagent.NewBackground(httpunixagent.BackgroundConfig{
		SocketPath:   socketPath,
		PIDFilePath:  "",
		AutoStart:    false,
		StartCommand: nil,
		StartTimeout: time.Second,
		ProbePath:    "/healthz",
	})
	if err != nil {
		stopServer()
		t.Fatalf("NewBackground() error = %v", err)
	}

	waitContext := waitForReady(t, stopServer, agent)

	_, err = os.Stat(pidFilePath)
	if err != nil {
		stopServer()
		t.Fatalf("Stat(pidfile) error = %v", err)
	}

	request, err := http.NewRequestWithContext(
		waitContext,
		http.MethodGet,
		agent.URL("/hello"),
		nil,
	)
	if err != nil {
		stopServer()
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}

	response, err := agent.Client().Do(request)
	if err != nil {
		stopServer()
		t.Fatalf("Do() error = %v", err)
	}

	_ = response.Body.Close()

	stopServer()

	err = <-serverDone
	if err != nil {
		t.Fatalf("ServeBackground() error = %v", err)
	}

	assertNotExist(t, pidFilePath, "pidfile")
	assertNotExist(t, socketPath, "socket")
}

func shortSocketTempDir(t *testing.T) string {
	t.Helper()

	//nolint:usetesting // t.TempDir can exceed macOS Unix socket path limits.
	directory, err := os.MkdirTemp("", "hua-*")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(directory) })

	return directory
}

func startBackgroundTestServer(
	t *testing.T,
	socketPath string,
	pidFilePath string,
) (context.CancelFunc, <-chan error) {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, "ok")
	})

	serverContext, stopServer := context.WithCancel(context.Background())
	serverDone := make(chan error, 1)

	go func() {
		serverDone <- httpunixagent.ServeBackground(serverContext, httpunixagent.BackgroundServerConfig{
			SocketPath:           socketPath,
			PIDFilePath:          pidFilePath,
			Handler:              mux,
			ReadHeaderTimeout:    0,
			ShutdownTimeout:      time.Second,
			SocketMode:           0,
			RuntimeDirectoryMode: 0,
		})
	}()

	return stopServer, serverDone
}

func waitForReady(
	t *testing.T,
	stopServer context.CancelFunc,
	agent *httpunixagent.Agent,
) context.Context {
	t.Helper()

	waitContext, cancelWait := context.WithTimeout(context.Background(), time.Second)
	t.Cleanup(cancelWait)

	for {
		err := agent.Ensure(waitContext)
		if err == nil {
			return waitContext
		}

		select {
		case <-waitContext.Done():
			stopServer()
			t.Fatalf("server did not become ready: %v", err)

		case <-time.After(10 * time.Millisecond):
		}
	}
}

func assertNotExist(t *testing.T, path string, name string) {
	t.Helper()

	_, err := os.Stat(path)
	if !os.IsNotExist(err) {
		t.Fatalf("Stat(%s) error = %v, want not exist", name, err)
	}
}

func TestServeBackgroundRejectsNilHandler(t *testing.T) {
	t.Parallel()

	err := httpunixagent.ServeBackground(context.Background(), httpunixagent.BackgroundServerConfig{
		SocketPath:           filepath.Join(t.TempDir(), "server.sock"),
		PIDFilePath:          filepath.Join(t.TempDir(), "server.pid"),
		Handler:              nil,
		ReadHeaderTimeout:    0,
		ShutdownTimeout:      0,
		SocketMode:           0,
		RuntimeDirectoryMode: 0,
	})
	if err == nil {
		t.Fatal("ServeBackground() error = nil, want non-nil")
	}
}

func TestClaimPIDFileRejectsRunningPID(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "server.pid")

	err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
	if err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	err = httpunixagent.ExportTestClaimPIDFile(path)
	if err == nil {
		t.Fatal("ExportTestClaimPIDFile() error = nil, want non-nil")
	}
}
