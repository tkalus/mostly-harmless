package httpunixagent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func ServeBackground(ctx context.Context, config BackgroundServerConfig) error {
	err := validateBackgroundServerConfig(config)
	if err != nil {
		return err
	}

	listener, cleanup, err := prepareBackgroundServer(ctx, config)
	if err != nil {
		return err
	}
	defer cleanup()

	server := &http.Server{
		Handler:           withInternalHealth(config.Handler),
		ReadHeaderTimeout: withDefaultTimeout(config.ReadHeaderTimeout),
	}

	return serveUntilCanceled(ctx, server, listener, withDefaultTimeout(config.ShutdownTimeout))
}

func validateBackgroundServerConfig(config BackgroundServerConfig) error {
	if config.SocketPath == "" {
		return errEmptySocket
	}

	if config.PIDFilePath == "" {
		return errEmptyPIDFile
	}

	if config.Handler == nil {
		return errNilHandler
	}

	return nil
}

func prepareBackgroundServer(
	ctx context.Context,
	config BackgroundServerConfig,
) (net.Listener, func(), error) {
	err := ensureParentDirectories(config)
	if err != nil {
		return nil, func() {}, err
	}

	file, err := claimPIDFile(config.PIDFilePath)
	if err != nil {
		return nil, func() {}, err
	}

	cleanupPIDFile := func() {
		_ = file.Close()
		_ = os.Remove(config.PIDFilePath)
	}

	err = removeSocketIfStale(ctx, config.SocketPath)
	if err != nil {
		cleanupPIDFile()

		return nil, func() {}, err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", config.SocketPath)
	if err != nil {
		cleanupPIDFile()

		return nil, func() {}, fmt.Errorf("listen on Unix socket %q: %w", config.SocketPath, err)
	}

	err = os.Chmod(config.SocketPath, withDefaultFileMode(config.SocketMode, socketMode))
	if err != nil {
		cleanupPIDFile()

		_ = listener.Close()
		_ = os.Remove(config.SocketPath)

		return nil, func() {}, fmt.Errorf("set socket permissions: %w", err)
	}

	cleanup := func() {
		_ = listener.Close()
		_ = os.Remove(config.SocketPath)

		cleanupPIDFile()
	}

	return listener, cleanup, nil
}

func serveUntilCanceled(
	ctx context.Context,
	server *http.Server,
	listener net.Listener,
	shutdownAfter time.Duration,
) error {
	serveErrors := make(chan error, 1)

	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
			err = nil
		}

		serveErrors <- err
	}()

	select {
	case err := <-serveErrors:
		return err

	case <-ctx.Done():
		shutdownContext, cancel := context.WithTimeout(
			context.WithoutCancel(ctx),
			shutdownAfter,
		)
		defer cancel()

		err := server.Shutdown(shutdownContext)
		if err != nil {
			return fmt.Errorf("shut down HTTP server: %w", err)
		}

		return <-serveErrors
	}
}

func claimPIDFile(path string) (*os.File, error) {
	for range 2 {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, socketMode)
		if err == nil {
			return writePIDFile(file, path)
		}

		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("create pidfile %q: %w", path, err)
		}

		running, inspectErr := pidFileProcessRunning(path)
		if inspectErr != nil {
			return nil, inspectErr
		}

		if running {
			return nil, fmt.Errorf("%w according to %q", errAlreadyRunning, path)
		}

		err = os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("remove stale pidfile %q: %w", path, err)
		}
	}

	return nil, fmt.Errorf("%w: %q", errClaimPIDFile, path)
}

func writePIDFile(file *os.File, path string) (*os.File, error) {
	_, err := fmt.Fprintf(file, "%d\n", os.Getpid())
	if err != nil {
		_ = file.Close()
		_ = os.Remove(path)

		return nil, fmt.Errorf("write pidfile %q: %w", path, err)
	}

	err = file.Sync()
	if err != nil {
		_ = file.Close()
		_ = os.Remove(path)

		return nil, fmt.Errorf("sync pidfile %q: %w", path, err)
	}

	return file, nil
}

func ensureParentDirectories(config BackgroundServerConfig) error {
	for _, path := range []string{config.SocketPath, config.PIDFilePath} {
		parent := filepath.Dir(path)
		mode := withDefaultFileMode(config.RuntimeDirectoryMode, runtimeDirectoryMode)

		err := os.MkdirAll(parent, mode)
		if err != nil {
			return fmt.Errorf("create directory %q: %w", parent, err)
		}
	}

	return nil
}

func withDefaultFileMode(value os.FileMode, fallback os.FileMode) os.FileMode {
	if value != 0 {
		return value
	}

	return fallback
}
