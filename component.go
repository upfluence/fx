package fx

import (
	"context"
	"net/http"
	"time"

	"github.com/upfluence/errors"
)

// Component is a long running part of the application: a server, a
// consumer, a background loop or a job.
//
// Run blocks until the work is done or the context is canceled, which
// happens when the App is stopping. It must then return promptly, a nil
// error or one wrapping context.Canceled are not reported.
type Component interface {
	Run(context.Context) error
}

// ComponentFunc adapts a function to a Component.
type ComponentFunc func(context.Context) error

func (fn ComponentFunc) Run(ctx context.Context) error { return fn(ctx) }

type namedComponent struct {
	Component

	name string
}

// Add registers a component run by Run. The App stops as soon as one of its
// components returns.
func (a *App) Add(name string, c Component) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.components = append(a.components, namedComponent{Component: c, name: name})
}

// AddHTTPServer registers a component serving srv. When the App stops, the
// server is shut down gracefully within the shutdown timeout.
func (a *App) AddHTTPServer(name string, srv *http.Server) {
	a.Add(name, &httpServer{srv: srv, timeout: a.opts.ShutdownTimeout})
}

type httpServer struct {
	srv     *http.Server
	timeout time.Duration
}

func (s *httpServer) Run(ctx context.Context) error {
	errc := make(chan error, 1)

	go func() { errc <- s.srv.ListenAndServe() }()

	select {
	case err := <-errc:
		return errors.Wrapf(err, "cant serve on %q", s.srv.Addr)
	case <-ctx.Done():
	}

	sctx, cancel := withTimeout(context.WithoutCancel(ctx), s.timeout)
	defer cancel()

	if err := s.srv.Shutdown(sctx); err != nil {
		return errors.Wrap(err, "cant shut the server down")
	}

	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return errors.Wrapf(err, "cant serve on %q", s.srv.Addr)
	}

	return nil
}

func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d == 0 {
		return context.WithCancel(ctx)
	}

	return context.WithTimeout(ctx, d)
}
