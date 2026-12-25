// Package lifecycle starts and stops a replica without losing requests.
//
//	lifecycle.go  the HTTP server with readiness and draining
//	lease.go      the sign of life that other replicas watch
//	loop.go       jobs that repeat
package lifecycle

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
)

const (
	// headerTimeout bounds how long a client may take to send its headers.
	headerTimeout = 10 * time.Second

	// maxHeader bounds the request line and the headers of a request. A
	// token and the cookies of a browser need a few kB. Go allows 1 MB
	// unless told otherwise, before anybody has signed in.
	maxHeader = 64 << 10

	// idleTimeout closes unused connections.
	idleTimeout = 2 * time.Minute
)

// Server is an HTTP server that reports when it can take requests.
type Server struct {
	server   *http.Server
	ready    func() bool
	draining atomic.Bool
	delay    time.Duration
	timeout  time.Duration
	logger   *otelzap.Logger

	// ending is called when the server stops taking requests.
	ending []func()

	// alive and able are further paths with the answers of `/healthz` and
	// `/readyz`.
	alive, able []string
}

// Option configures a Server.
type Option func(*Server)

// WithReadiness adds a condition for being ready.
func WithReadiness(ready func() bool) Option {
	return func(server *Server) { server.ready = ready }
}

// WithProbePaths serves the answer of `/healthz` at alive as well, and the
// one of `/readyz` at able, for probes that were written for another
// server and ask at its paths.
func WithProbePaths(alive, able string) Option {
	return func(server *Server) {
		server.alive, server.able = append(server.alive, alive), append(server.able, able)
	}
}

// WithDrainDelay sets how long to keep serving after reporting not ready.
func WithDrainDelay(delay time.Duration) Option {
	return func(server *Server) { server.delay = delay }
}

// WithDrainTimeout sets how long open requests may take to finish.
func WithDrainTimeout(timeout time.Duration) Option {
	return func(server *Server) { server.timeout = timeout }
}

// WithOnShutdown calls a function when the server stops taking requests,
// after the drain delay and before it waits for the open ones. It is for
// ending streams that would otherwise wait for a client until the drain
// timeout.
func WithOnShutdown(end func()) Option {
	return func(server *Server) { server.ending = append(server.ending, end) }
}

// NewServer returns a server for the mux, and adds `/healthz` and `/readyz`
// to it.
func NewServer(address string, mux *http.ServeMux, logger *otelzap.Logger, options ...Option) *Server {
	// Load balancers can speak HTTP/2 without TLS, which has no limit on
	// the size of a request body on Cloud Run.
	protocols := &http.Protocols{}
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	server := &Server{
		ready:  func() bool { return true },
		logger: logger,
		server: &http.Server{
			Addr: address, Handler: mux, Protocols: protocols,
			ReadHeaderTimeout: headerTimeout, IdleTimeout: idleTimeout, MaxHeaderBytes: maxHeader,
		},
	}

	server.server.Handler = server.closing(mux)

	for _, option := range options {
		option(server)
	}

	for _, end := range server.ending {
		server.server.RegisterOnShutdown(end)
	}

	for _, path := range append([]string{"/healthz"}, server.alive...) {
		mux.HandleFunc("GET "+path, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	}

	for _, path := range append([]string{"/readyz"}, server.able...) {
		mux.HandleFunc("GET "+path, func(writer http.ResponseWriter, _ *http.Request) {
			if server.draining.Load() || !server.ready() {
				writer.WriteHeader(http.StatusServiceUnavailable)

				return
			}

			writer.WriteHeader(http.StatusOK)
		})
	}

	return server
}

// closing tells whoever sends a request to a draining server not to use the
// connection again. Stopping closes the idle connections, and a load
// balancer that sends a request on one in that moment loses it: the request
// may have arrived, so a balancer doesn't send it elsewhere, and the client
// gets a 502. A connection that was closed after an answer is never reused,
// so during the drain delay the balancer runs out of connections to this
// replica, and at the end it can only fail to open a new one, which is safe
// to try elsewhere. With HTTP/2 the header becomes a GOAWAY.
func (server *Server) closing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if server.draining.Load() {
			writer.Header().Set("Connection", "close")
		}

		next.ServeHTTP(writer, request)
	})
}

// Run serves until ctx ends, then drains: it reports not ready, waits for the
// load balancer to notice and lets open requests finish.
func (server *Server) Run(ctx context.Context) humane.Error {
	listener, listenErr := (&net.ListenConfig{}).Listen(ctx, "tcp", server.server.Addr)
	if listenErr != nil {
		return humane.Wrap(listenErr, "The server can't listen on "+server.server.Addr+".", "Check that nothing else uses the port.")
	}

	failed := make(chan error, 1)
	go func() { failed <- server.server.Serve(listener) }()

	server.logger.Ctx(ctx).Info("listening", zap.String("address", listener.Addr().String()))

	select {
	case serveErr := <-failed:
		return humane.Wrap(serveErr, "The server stopped unexpectedly.", "See the cause.")
	case <-ctx.Done():
	}

	return server.drain(context.WithoutCancel(ctx))
}

func (server *Server) drain(ctx context.Context) humane.Error {
	server.draining.Store(true)
	server.logger.Ctx(ctx).Info("draining", zap.Duration("delay", server.delay), zap.Duration("timeout", server.timeout))

	select {
	case <-ctx.Done():
	case <-time.After(server.delay):
	}

	drainCtx, cancel := context.WithTimeout(ctx, server.timeout)
	defer cancel()

	if shutdownErr := server.server.Shutdown(drainCtx); shutdownErr != nil {
		_ = server.server.Close()

		if errors.Is(shutdownErr, context.DeadlineExceeded) {
			return humane.Wrap(shutdownErr, "Some streams were still open when the time for draining ran out.", "Raise `server.drainTimeout`.")
		}

		return humane.Wrap(shutdownErr, "The server could not shut down cleanly.", "See the cause.")
	}

	return nil
}
