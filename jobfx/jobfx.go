// Package jobfx is the stack of the programs running a task once and
// exiting, e.g. the cron jobs.
//
//	func main() {
//		jobfx.Main(
//			func(ctx context.Context, app *fx.App, _ fx.NoConfig) error {
//				db, err := deps.DB.Get(ctx, app)
//
//				if err != nil {
//					return err
//				}
//
//				return watcher.New(db).Sync(ctx)
//			},
//			jobfx.WithName("watcher"),
//		)
//	}
//
// The job is traced as the root span of a trace, its context is canceled
// by SIGINT and SIGTERM. There is no control server unless
// fx.WithControlAddr is given: when PUSH_GATEWAY_URL is set, the metrics are
// pushed to that Prometheus push gateway every 15 seconds and once more when
// the job ends. Nothing is pushed when it is empty.
package jobfx

import (
	"context"
	"slices"

	"github.com/upfluence/errors"
	"github.com/upfluence/tracing"
	"github.com/upfluence/tracing/record"

	"github.com/upfluence/fx"
)

const defaultName = "job"

// JobFunc runs the job, T is its configuration, see fx.Main.
type JobFunc[T any] func(context.Context, *fx.App, T) error

// Option configures the stack.
type Option func(*options)

type options struct {
	name       string
	appOptions []fx.Option
}

func newOptions(opts []Option) options {
	o := options{appOptions: []fx.Option{fx.WithControlAddr("")}}

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// WithName sets the name of the job, used as the name of its span. Default
// is the name of the application.
func WithName(name string) Option {
	return func(o *options) { o.name = name }
}

// WithAppOptions configures the App.
func WithAppOptions(opts ...fx.Option) Option {
	return func(o *options) {
		o.appOptions = append(slices.Clone(o.appOptions), opts...)
	}
}

// Main runs job, see fx.Main.
func Main[T any](job JobFunc[T], opts ...Option) {
	o := newOptions(opts)

	fx.Main(wrap(o, job), o.appOptions...)
}

// Exec is Main without exiting the process, see fx.Exec.
func Exec[T any](ctx context.Context, job JobFunc[T], opts ...Option) error {
	o := newOptions(opts)

	return errors.WithStack(fx.Exec(ctx, wrap(o, job), o.appOptions...))
}

func wrap[T any](o options, job JobFunc[T]) fx.SetupFunc[T] {
	return func(_ context.Context, app *fx.App, c T) error {
		app.Add(
			defaultName,
			fx.ComponentFunc(
				func(ctx context.Context) error { return run(ctx, o, app, job, c) },
			),
		)

		return nil
	}
}

func run[T any](ctx context.Context, o options, app *fx.App, job JobFunc[T], c T) error {
	name := o.name

	if name == "" {
		name = app.Peer().AppName
	}

	if name == "" {
		name = defaultName
	}

	// A job is an entry point of the application: its span is a consumer
	// span, so that the default sampler lets it start a trace.
	ctx, span := app.Tracer().Start(
		ctx,
		name,
		tracing.WithKind(record.KindConsumer),
	)
	defer span.End()

	err := job(ctx, app, c)

	if err != nil && !errors.Is(err, context.Canceled) {
		span.RecordError(err)
		span.SetStatus(record.StatusError, "job failed")
	}

	return err
}
