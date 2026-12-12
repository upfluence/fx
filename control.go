package fx

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/pprof"
	"slices"
	"strings"
	"sync"

	"github.com/upfluence/pkg/v2/group"
)

// Pinger checks that a dependency of the application is available.
type Pinger interface {
	Ping(context.Context) error
}

// PingerFunc adapts a function to a Pinger.
type PingerFunc func(context.Context) error

func (fn PingerFunc) Ping(ctx context.Context) error { return fn(ctx) }

type check struct {
	name string
	p    Pinger
}

// Check registers a readiness check, run by the /readiness endpoint.
func (a *App) Check(name string, p Pinger) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.checks = append(a.checks, check{name: name, p: p})
}

type control struct {
	pattern string
	h       http.Handler
}

// HandleControl serves h at pattern with the control endpoints, e.g. for a
// component describing the application. It must be called before Run.
func (a *App) HandleControl(pattern string, h http.Handler) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.controls = append(a.controls, control{pattern: pattern, h: h})
}

// MountControl mounts the control endpoints on mux:
//
//   - /healthcheck: liveness, always succeeds
//   - /readiness: runs the checks registered with Check
//   - /metrics: the metrics, when the stats collector serves them
//   - /debug/pprof/: the profiles, only in debug mode
//   - the endpoints registered with HandleControl
func (a *App) MountControl(mux *http.ServeMux) {
	mux.HandleFunc("/healthcheck", healthcheck)
	mux.HandleFunc("/readiness", a.readiness)

	if h, ok := a.opts.statsCol.(interface{ Handler() http.Handler }); ok {
		mux.Handle("/metrics", h.Handler())
	}

	if a.opts.Debug {
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	}

	a.mu.Lock()
	cs := slices.Clone(a.controls)
	a.mu.Unlock()

	for _, c := range cs {
		mux.Handle(c.pattern, c.h)
	}
}

// ControlHandler returns a handler serving the control endpoints.
func (a *App) ControlHandler() http.Handler {
	mux := http.NewServeMux()

	a.MountControl(mux)

	return mux
}

func healthcheck(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (a *App) readiness(w http.ResponseWriter, r *http.Request) {
	errs := a.runChecks(r.Context())

	if len(errs) == 0 {
		healthcheck(w, r)

		return
	}

	var b strings.Builder

	for _, name := range slices.Sorted(maps.Keys(errs)) {
		fmt.Fprintf(&b, "%s: %s\n", name, errs[name])
	}

	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(b.String()))
}

func (a *App) runChecks(ctx context.Context) map[string]error {
	a.mu.Lock()
	cs := slices.Clone(a.checks)
	a.mu.Unlock()

	ctx, cancel := withTimeout(ctx, a.opts.CheckTimeout)
	defer cancel()

	var (
		mu   sync.Mutex
		errs = make(map[string]error)

		g = group.WaitGroup(ctx)
	)

	for _, c := range cs {
		g.Do(
			func(ctx context.Context) error {
				if err := c.p.Ping(ctx); err != nil {
					mu.Lock()
					errs[c.name] = err
					mu.Unlock()
				}

				return nil
			},
		)
	}

	_ = g.Wait()

	return errs
}
