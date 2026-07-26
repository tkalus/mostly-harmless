package httpunixagent_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"tkalus.dev/mostly-harmless/httpunixagent"
)

func TestRuntimePathsUsesXDGRuntimeDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/runtime-user")

	socketPath, pidFilePath := httpunixagent.RuntimePaths("example")

	if socketPath != filepath.Join("/tmp/runtime-user", "example", "example.sock") {
		t.Fatalf("socketPath = %q", socketPath)
	}

	if pidFilePath != filepath.Join("/tmp/runtime-user", "example", "example.pid") {
		t.Fatalf("pidFilePath = %q", pidFilePath)
	}
}

func TestRuntimePathsFallsBackToTempDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")

	socketPath, pidFilePath := httpunixagent.RuntimePaths("example")
	expectedDirectory := filepath.Join(os.TempDir(), "example-"+itoaUID())

	if socketPath != filepath.Join(expectedDirectory, "example.sock") {
		t.Fatalf("socketPath = %q", socketPath)
	}

	if pidFilePath != filepath.Join(expectedDirectory, "example.pid") {
		t.Fatalf("pidFilePath = %q", pidFilePath)
	}
}

func TestInheritedCommandConfiguresEnvironmentAndStreams(t *testing.T) {
	t.Parallel()

	command := httpunixagent.InheritedCommand(context.Background(), "/bin/example", "serve")

	if command.Path != "/bin/example" {
		t.Fatalf("Path = %q", command.Path)
	}

	if len(command.Args) != 2 || command.Args[1] != "serve" {
		t.Fatalf("Args = %#v", command.Args)
	}

	if command.Stdin != os.Stdin || command.Stdout != os.Stdout || command.Stderr != os.Stderr {
		t.Fatal("standard streams were not inherited")
	}

	if len(command.Env) == 0 {
		t.Fatal("Env is empty")
	}
}

func itoaUID() string {
	return strconv.Itoa(os.Getuid())
}
