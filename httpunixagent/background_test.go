package httpunixagent_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"tkalus.dev/mostly-harmless/httpunixagent"
)

func TestNewBackgroundRejectsMissingAutostartInputs(t *testing.T) {
	t.Parallel()

	_, err := httpunixagent.NewBackground(httpunixagent.BackgroundConfig{
		SocketPath:   "/tmp/example.sock",
		PIDFilePath:  "",
		AutoStart:    true,
		StartCommand: nil,
		StartTimeout: 0,
		ProbePath:    "",
	})
	if err == nil {
		t.Fatal("NewBackground() error = nil, want non-nil")
	}
}

func TestBackgroundEnsureWithoutAutostartReturnsError(t *testing.T) {
	t.Parallel()

	agent, err := httpunixagent.NewBackground(httpunixagent.BackgroundConfig{
		SocketPath:   filepath.Join(t.TempDir(), "missing.sock"),
		AutoStart:    false,
		StartTimeout: 10 * time.Millisecond,
		ProbePath:    "/healthz",
		PIDFilePath:  "",
		StartCommand: nil,
	})
	if err != nil {
		t.Fatalf("NewBackground() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = agent.Ensure(ctx)
	if err == nil {
		t.Fatal("Ensure() error = nil, want non-nil")
	}
}

func TestPIDFileProcessRunning(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		contents    string
		wantRunning bool
		wantErr     bool
	}{
		{
			name:        "current process",
			contents:    strconv.Itoa(os.Getpid()),
			wantRunning: true,
			wantErr:     false,
		},
		{
			name:        "empty",
			contents:    "\n",
			wantRunning: false,
			wantErr:     true,
		},
		{
			name:        "invalid",
			contents:    "not-a-pid",
			wantRunning: false,
			wantErr:     true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "server.pid")

			err := os.WriteFile(path, []byte(test.contents), 0o600)
			if err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}

			running, err := httpunixagent.ExportTestPIDFileProcessRunning(path)
			if (err != nil) != test.wantErr {
				t.Fatalf("ExportTestPIDFileProcessRunning() error = %v, wantErr %v", err, test.wantErr)
			}

			if running != test.wantRunning {
				t.Fatalf("ExportTestPIDFileProcessRunning() running = %v, want %v", running, test.wantRunning)
			}
		})
	}
}

func TestRemoveSocketIfStaleRefusesNonSocket(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "not-a-socket")

	err := os.WriteFile(path, []byte("nope"), 0o600)
	if err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	err = httpunixagent.ExportTestRemoveSocketIfStale(path)
	if err == nil {
		t.Fatal("ExportTestRemoveSocketIfStale() error = nil, want non-nil")
	}
}

func TestRemoveSocketIfStaleRemovesStaleSocket(t *testing.T) {
	t.Parallel()

	//nolint:usetesting // t.TempDir can exceed macOS Unix socket path limits.
	directory, err := os.MkdirTemp("", "hua-*")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(directory) })

	path := filepath.Join(directory, "stale.sock")

	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	err = listener.Close()
	if err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	err = httpunixagent.ExportTestRemoveSocketIfStale(path)
	if err != nil {
		t.Fatalf("ExportTestRemoveSocketIfStale() error = %v", err)
	}

	_, err = os.Lstat(path)
	if !os.IsNotExist(err) {
		t.Fatalf("Lstat() error = %v, want not exist", err)
	}
}

func TestRemoveSocketIfStaleRefusesActiveSocket(t *testing.T) {
	t.Parallel()

	//nolint:usetesting // t.TempDir can exceed macOS Unix socket path limits.
	directory, err := os.MkdirTemp("", "hua-*")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(directory) })

	path := filepath.Join(directory, "active.sock")

	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}

		_ = connection.Close()
	}()

	err = httpunixagent.ExportTestRemoveSocketIfStale(path)
	if err == nil {
		t.Fatal("ExportTestRemoveSocketIfStale() error = nil, want non-nil")
	}
}
