package httpunixagent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

func NewAttached(config AttachedConfig) (*Agent, error) {
	if config.Handler == nil {
		return nil, errNilHandler
	}

	listener := newPipeListener()
	server := &http.Server{
		Handler:           withInternalHealth(config.Handler),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	serveDone := make(chan error, 1)

	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
			err = nil
		}

		serveDone <- err
	}()

	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _ string, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		},
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   defaultClientTimeout,
	}

	probePath := withDefaultString(config.ProbePath, defaultProbePath)
	agentURL := func(path string) string {
		if path == "" || path[0] != '/' {
			path = "/" + path
		}

		return "http://httpunixagent" + path
	}

	attached := &attachedAgent{
		client:       client,
		url:          agentURL,
		probePath:    probePath,
		startTimeout: withDefaultTimeout(config.StartTimeout),
		server:       server,
		listener:     listener,
		transport:    transport,
		serveDone:    serveDone,
		closeOnce:    sync.Once{},
	}

	return &Agent{
		client: client,
		url:    agentURL,
		ensure: attached.ensure,
		close:  attached.close,
	}, nil
}

type attachedAgent struct {
	client       *http.Client
	url          func(string) string
	probePath    string
	startTimeout time.Duration
	server       *http.Server
	listener     *pipeListener
	transport    *http.Transport
	serveDone    chan error
	closeOnce    sync.Once
}

func (a *attachedAgent) ensure(ctx context.Context) error {
	timeoutContext, cancel := context.WithTimeout(ctx, a.startTimeout)
	defer cancel()

	err := probe(timeoutContext, a.client, a.url(a.probePath))
	if err != nil {
		return fmt.Errorf("wait for attached server: %w", err)
	}

	return nil
}

func (a *attachedAgent) close(ctx context.Context) error {
	var shutdownErr error

	a.closeOnce.Do(func() {
		a.transport.CloseIdleConnections()
		shutdownErr = a.server.Shutdown(ctx)
		_ = a.listener.Close()

		serveErr := <-a.serveDone
		if shutdownErr == nil {
			shutdownErr = serveErr
		}
	})

	return shutdownErr
}
