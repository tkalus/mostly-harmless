package httpunixagent

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func pidFileProcessRunning(path string) (bool, error) {
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("read pidfile %q: %w", path, err)
	}

	pidText := strings.TrimSpace(string(contents))
	if pidText == "" {
		return false, fmt.Errorf("%w: %q", errPIDFileEmpty, path)
	}

	pid, err := strconv.Atoi(pidText)
	if err != nil {
		return false, fmt.Errorf("parse pidfile %q: %w", path, err)
	}

	if pid <= 0 {
		return false, fmt.Errorf("%w: %q contains %d", errInvalidPID, path, pid)
	}

	running, err := processRunning(pid)
	if err != nil {
		return false, err
	}

	return running, nil
}

func processRunning(pid int) (bool, error) {
	err := syscall.Kill(pid, 0)

	switch {
	case err == nil:
		return true, nil

	case errors.Is(err, syscall.EPERM):
		return true, nil

	case errors.Is(err, syscall.ESRCH):
		return false, nil

	default:
		return false, fmt.Errorf("inspect process %d: %w", pid, err)
	}
}
