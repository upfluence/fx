package fx

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/upfluence/errors"
	"github.com/upfluence/pkg/v2/error_logger"
	pkglog "github.com/upfluence/pkg/v2/log"
)

const controlReadHeaderTimeout = 5 * time.Second

// SetupFunc builds the application from its configuration: it registers
// its components, stop functions and readiness checks on the App.
type SetupFunc[T any] func(context.Context, *App, T) error

// NoConfig is the configuration of the applications without any.
type NoConfig struct{}

// Main reads the configuration, builds an App, calls setup and runs the App
// until one of its components returns or a signal is received. It exits the
// process with the status 1 when any of these steps fails.
//
// The configuration T is a struct read from the environment and the flags,
// see github.com/upfluence/cfg. The default values are given by its default
// struct tags. The -h flag prints the configuration of the application, the
// settings of the App and the configurations registered with WithConfig and
// WithConfigOf.
func Main[T any](setup SetupFunc[T], opts ...Option) {
	err := Exec(context.Background(), setup, opts...)

	if err != nil {
		pkglog.WithError(err).Error("the application failed")
	}

	error_logger.Close()

	if err != nil {
		os.Exit(1)
	}
}

// Exec is Main without exiting the process: it returns the error.
//
// The context given to setup and to the components is canceled by the
// first signal received. The following ones are not caught anymore and
// terminate the process.
func Exec[T any](ctx context.Context, setup SetupFunc[T], opts ...Option) error {
	o := newOptions(opts)

	if err := o.validate(); err != nil {
		return err
	}

	c, err := initialConfig[T](&o)

	if err != nil {
		return err
	}

	if err := o.populate(ctx, &c); err != nil {
		return err
	}

	app, err := newApp(o)

	if err != nil {
		return errors.Wrap(err, "cant build the app")
	}

	ctx, stop := signal.NotifyContext(ctx, o.signals...)
	defer stop()

	go func() {
		<-ctx.Done()
		stop()
	}()

	if err := setup(ctx, app, c); err != nil {
		return errors.Combine(errors.Wrap(err, "cant set the app up"), app.Close())
	}

	return app.Run(ctx)
}

type result struct {
	name string
	err  error
}

// Run runs the components until one of them returns or ctx is canceled.
// It then cancels the others, waits for them within the shutdown timeout,
// and closes the App.
func (a *App) Run(ctx context.Context) error {
	a.mu.Lock()

	if a.started {
		a.mu.Unlock()

		return errAlreadyRun
	}

	a.started = true
	cs := slices.Clone(a.components)
	a.mu.Unlock()

	if a.opts.ControlAddr != "" {
		cs = append(cs, a.controlServer())
	}

	a.Logger().Logf(
		a.ComponentLogLevel(LogComponent),
		"Service %s %s",
		a.peer.InstanceName,
		a.peer.Version.String(),
	)

	return errors.Combine(a.run(ctx, cs), a.Close())
}

func (a *App) controlServer() namedComponent {
	return namedComponent{
		name: "control",
		Component: &httpServer{
			srv: &http.Server{
				Addr:              a.opts.ControlAddr,
				Handler:           a.ControlHandler(),
				ReadHeaderTimeout: controlReadHeaderTimeout,
			},
			timeout: a.opts.ShutdownTimeout,
		},
	}
}

func (a *App) run(ctx context.Context, cs []namedComponent) error {
	if len(cs) == 0 {
		return nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	resc := make(chan result, len(cs))

	for _, c := range cs {
		a.Logger().Logf(a.ComponentLogLevel(LogComponent), "Starting %s", c.name)

		go func() {
			err := c.Run(ctx)

			cancel()

			resc <- result{name: c.name, err: err}
		}()
	}

	<-ctx.Done()

	var (
		errs    []error
		pending = make(map[string]int, len(cs))
		timeout <-chan time.Time
	)

	for _, c := range cs {
		pending[c.name]++
	}

	if d := a.opts.ShutdownTimeout; d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()

		timeout = t.C
	}

	for len(pending) > 0 {
		select {
		case res := <-resc:
			if pending[res.name]--; pending[res.name] == 0 {
				delete(pending, res.name)
			}

			a.Logger().Logf(a.ComponentLogLevel(LogComponent), "%s stopped", res.name)

			if res.err != nil && !errors.Is(res.err, context.Canceled) {
				errs = append(errs, errors.Wrapf(res.err, "%s failed", res.name))
			}
		case <-timeout:
			return errors.Combine(
				append(errs, shutdownTimeoutError(pending))...,
			)
		}
	}

	return errors.WrapErrors(errs)
}

func shutdownTimeoutError(pending map[string]int) error {
	names := make([]string, 0, len(pending))

	for name := range pending {
		names = append(names, name)
	}

	slices.Sort(names)

	return errors.Newf("fx: shutdown timed out waiting for %v", names)
}
