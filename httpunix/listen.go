// Copyright (c) 2019, 2020 Tamás Gulácsi.
// Copyright (c) 2026 T Kalus.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package httpunix

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultReadHeaderTimeout = 15 * time.Second
	defaultShutdownTimeout   = 3 * time.Second
	defaultIdleTimeout       = 5 * time.Minute
)

// ListenAndServe serves HTTP using either a TCP address or a Unix socket address.
//
// For Unix sockets, addr may use unix:/path/to.sock, unix:///path/to.sock, or
// http+unix:/path/to.sock. ListenAndServe removes any existing filesystem entry
// at the socket path before listening.
//
// hndl may be any http.Handler, including *http.ServeMux. The server shuts down
// when ctx is canceled.
func ListenAndServe(ctx context.Context, addr string, hndl http.Handler) error {
	return ListenAndServeSrv(ctx, addr, &http.Server{
		Handler: hndl,

		// ReadTimeout is the maximum duration for reading the entire
		// request, including the body.
		//
		// Because ReadTimeout does not let Handlers make per-request
		// decisions on each request body's acceptable deadline or
		// upload rate, most users will prefer to use
		// ReadHeaderTimeout. It is valid to use them both.
		ReadTimeout: time.Minute,

		// ReadHeaderTimeout is the amount of time allowed to read
		// request headers. The connection's read deadline is reset
		// after reading the headers and the Handler can decide what
		// is considered too slow for the body. If ReadHeaderTimeout
		// is zero, the value of ReadTimeout is used. If both are
		// zero, there is no timeout.
		ReadHeaderTimeout: defaultReadHeaderTimeout,

		// WriteTimeout is the maximum duration before timing out
		// writes of the response. It is reset whenever a new
		// request's header is read. Like ReadTimeout, it does not
		// let Handlers make decisions on a per-request basis.
		WriteTimeout: time.Hour,

		// IdleTimeout is the maximum amount of time to wait for the
		// next request when keep-alives are enabled. If IdleTimeout
		// is zero, the value of ReadTimeout is used. If both are
		// zero, there is no timeout.
		IdleTimeout: defaultIdleTimeout,
	})
}

// ListenAndServeSrv serves srv using either a TCP address or a Unix socket address.
//
// It follows the same address handling and shutdown behavior as ListenAndServe,
// but uses the supplied *http.Server so callers can configure timeouts and other
// server settings directly.
func ListenAndServeSrv(ctx context.Context, addr string, srv *http.Server) error {
	addr = strings.TrimPrefix(addr, "http+")

	listener, unixSocket, err := listen(ctx, addr, srv)
	if err != nil {
		return err
	}

	if listener != nil {
		defer listener.Close()
	}

	go func() {
		<-ctx.Done()

		if listener != nil {
			_ = listener.Close()
		}

		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultShutdownTimeout)
		defer cancel()

		err := srv.Shutdown(shutdownCtx)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.DebugContext(ctx, "Shutdown", "err", err)
		}

		_ = srv.Close()
	}()

	if unixSocket {
		err := srv.Serve(listener)
		if err != nil {
			return fmt.Errorf("serve unix socket: %w", err)
		}

		return nil
	}

	err = srv.ListenAndServe()
	if err != nil {
		return fmt.Errorf("listen and serve: %w", err)
	}

	return nil
}

func listen(ctx context.Context, addr string, srv *http.Server) (net.Listener, bool, error) {
	if !strings.HasPrefix(addr, "unix:") {
		srv.Addr = addr

		return nil, false, nil
	}

	srv.Addr = addr
	addrU := addr
	addr = strings.TrimPrefix(addr[4:], "://")
	addr = strings.TrimPrefix(addr, ":")
	_ = os.Remove(addr)
	slog.DebugContext(ctx, "Listen", "addr", addr)

	listenConfig := net.ListenConfig{}

	listener, err := listenConfig.Listen(ctx, "unix", addr)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", addrU, err)
	}

	return listener, true, nil
}
