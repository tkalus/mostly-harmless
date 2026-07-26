package httpunixagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"time"
)

const (
	defaultClientTimeout = 30 * time.Second
	defaultProbePath     = "/healthz"
	defaultProbeTimeout  = 250 * time.Millisecond
	defaultPollInterval  = 25 * time.Millisecond
	defaultStartTimeout  = 5 * time.Second
	readHeaderTimeout    = 5 * time.Second
	runtimeDirectoryMode = 0o700
	shutdownTimeout      = 5 * time.Second
	socketMode           = 0o600
	staleSocketTimeout   = 100 * time.Millisecond
)

var (
	errProbeStatus    = errors.New("httpunixagent: probe returned unsuccessful status")
	errUnavailable    = errors.New("httpunixagent: server unavailable")
	errNilHandler     = errors.New("httpunixagent: handler must not be nil")
	errEmptySocket    = errors.New("httpunixagent: socket path must not be empty")
	errEmptyPIDFile   = errors.New("httpunixagent: pidfile path must not be empty")
	errNilCommand     = errors.New("httpunixagent: start command must not be nil")
	errCommandFactory = errors.New("httpunixagent: start command returned nil")
	errNonSocket      = errors.New("httpunixagent: refusing to remove non-socket path")
	errActiveSocket   = errors.New("httpunixagent: unix socket is already accepting connections")
	errPIDFileEmpty   = errors.New("httpunixagent: pidfile is empty")
	errInvalidPID     = errors.New("httpunixagent: pidfile contains invalid pid")
	errAlreadyRunning = errors.New("httpunixagent: server is already running")
	errClaimPIDFile   = errors.New("httpunixagent: could not claim pidfile")
)

type BackgroundConfig struct {
	SocketPath   string
	PIDFilePath  string
	AutoStart    bool
	StartCommand func(context.Context) *exec.Cmd
	StartTimeout time.Duration
	ProbePath    string
}

type AttachedConfig struct {
	Handler      http.Handler
	StartTimeout time.Duration
	ProbePath    string
}

type BackgroundServerConfig struct {
	SocketPath           string
	PIDFilePath          string
	Handler              http.Handler
	ReadHeaderTimeout    time.Duration
	ShutdownTimeout      time.Duration
	SocketMode           os.FileMode
	RuntimeDirectoryMode os.FileMode
}

type Agent struct {
	client *http.Client
	url    func(string) string
	ensure func(context.Context) error
	close  func(context.Context) error
}

type healthResponse struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
}

func (a *Agent) Client() *http.Client {
	return a.client
}

func (a *Agent) URL(path string) string {
	return a.url(path)
}

func (a *Agent) Ensure(ctx context.Context) error {
	return a.ensure(ctx)
}

func (a *Agent) Close(ctx context.Context) error {
	return a.close(ctx)
}

func probe(ctx context.Context, client *http.Client, url string) error {
	probeContext, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(probeContext, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("create probe request: %w", err)
	}

	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send probe request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%w: %s", errProbeStatus, response.Status)
	}

	return nil
}

func withDefaultTimeout(value time.Duration) time.Duration {
	if value > 0 {
		return value
	}

	return defaultStartTimeout
}

func withDefaultString(value string, fallback string) string {
	if value != "" {
		return value
	}

	return fallback
}

func withInternalHealth(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == defaultProbePath &&
			(request.Method == http.MethodGet || request.Method == http.MethodHead) {
			writeHealth(writer)

			return
		}

		handler.ServeHTTP(writer, request)
	})
}

func writeHealth(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)

	err := json.NewEncoder(writer).Encode(healthResponse{
		OK:     true,
		Status: "healthy",
	})
	if err != nil {
		return
	}
}
