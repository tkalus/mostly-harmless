package httpunixagent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"tkalus.dev/mostly-harmless/httpunix"
)

func NewBackground(config BackgroundConfig) (*Agent, error) {
	if config.SocketPath == "" {
		return nil, errEmptySocket
	}

	if config.AutoStart {
		if config.PIDFilePath == "" {
			return nil, errEmptyPIDFile
		}

		if config.StartCommand == nil {
			return nil, errNilCommand
		}
	}

	transport, _ := httpunix.NewTransport(config.SocketPath)
	transport.RegisterLocation("httpunixagent", config.SocketPath)

	client := &http.Client{
		Transport: transport,
		Timeout:   defaultClientTimeout,
	}

	probePath := withDefaultString(config.ProbePath, defaultProbePath)
	startTimeout := withDefaultTimeout(config.StartTimeout)
	agentURL := func(path string) string {
		return httpunix.URL("httpunixagent", path)
	}

	background := &backgroundAgent{
		config:       config,
		client:       client,
		url:          agentURL,
		probePath:    probePath,
		startTimeout: startTimeout,
	}

	return &Agent{
		client: client,
		url:    agentURL,
		ensure: background.ensure,
		close:  func(context.Context) error { return nil },
	}, nil
}

type backgroundAgent struct {
	config       BackgroundConfig
	client       *http.Client
	url          func(string) string
	probePath    string
	startTimeout time.Duration
}

func (a *backgroundAgent) ensure(ctx context.Context) error {
	if a.available(ctx) {
		return nil
	}

	if !a.config.AutoStart {
		return errUnavailable
	}

	running, err := pidFileProcessRunning(a.config.PIDFilePath)
	if err != nil {
		return err
	}

	if running {
		return a.wait(ctx)
	}

	err = removeStaleRuntimeFiles(ctx, a.config.PIDFilePath, a.config.SocketPath)
	if err != nil {
		return err
	}

	err = a.start(ctx)
	if err != nil {
		return err
	}

	return a.wait(ctx)
}

func (a *backgroundAgent) available(ctx context.Context) bool {
	return probe(ctx, a.client, a.url(a.probePath)) == nil
}

func (a *backgroundAgent) start(ctx context.Context) error {
	command := a.config.StartCommand(ctx)
	if command == nil {
		return errCommandFactory
	}

	err := command.Start()
	if err != nil {
		return fmt.Errorf("start server subprocess: %w", err)
	}

	err = command.Process.Release()
	if err != nil {
		return fmt.Errorf("release server subprocess handle: %w", err)
	}

	return nil
}

func (a *backgroundAgent) wait(ctx context.Context) error {
	timeoutContext, cancel := context.WithTimeout(ctx, a.startTimeout)
	defer cancel()

	ticker := time.NewTicker(defaultPollInterval)
	defer ticker.Stop()

	var lastErr error

	for {
		lastErr = probe(timeoutContext, a.client, a.url(a.probePath))
		if lastErr == nil {
			return nil
		}

		select {
		case <-timeoutContext.Done():
			return fmt.Errorf("wait for server at %q: %w", a.config.SocketPath, lastErr)

		case <-ticker.C:
		}
	}
}

func removeStaleRuntimeFiles(ctx context.Context, pidFilePath string, socketPath string) error {
	running, err := pidFileProcessRunning(pidFilePath)
	if err != nil {
		return err
	}

	if !running {
		err = os.Remove(pidFilePath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove stale pidfile %q: %w", pidFilePath, err)
		}
	}

	return removeSocketIfStale(ctx, socketPath)
}

func removeSocketIfStale(ctx context.Context, path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("inspect socket path %q: %w", path, err)
	}

	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %q", errNonSocket, path)
	}

	dialContext, cancel := context.WithTimeout(ctx, staleSocketTimeout)
	defer cancel()

	connection, dialErr := (&net.Dialer{}).DialContext(dialContext, "unix", path)
	if dialErr == nil {
		_ = connection.Close()

		return fmt.Errorf("%w: %q", errActiveSocket, path)
	}

	err = os.Remove(path)
	if err != nil {
		return fmt.Errorf("remove stale socket %q: %w", path, err)
	}

	return nil
}
