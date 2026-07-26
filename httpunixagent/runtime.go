package httpunixagent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func RuntimePaths(name string) (string, string) {
	runtimeDirectory := os.Getenv("XDG_RUNTIME_DIR")

	if runtimeDirectory == "" {
		runtimeDirectory = filepath.Join(
			os.TempDir(),
			fmt.Sprintf("%s-%d", name, os.Getuid()),
		)
	} else {
		runtimeDirectory = filepath.Join(runtimeDirectory, name)
	}

	return filepath.Join(runtimeDirectory, name+".sock"),
		filepath.Join(runtimeDirectory, name+".pid")
}

func InheritedCommand(ctx context.Context, executable string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, executable, args...)

	// This is intentionally not daemonized. The child inherits the current
	// process environment, standard streams, session, and process group.
	command.Env = os.Environ()
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	return command
}
