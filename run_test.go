package fx

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"
	"github.com/upfluence/pkg/v2/peer"
	"github.com/upfluence/stats"
	"github.com/upfluence/tracing"
	"github.com/upfluence/tracing/collector"
	"github.com/upfluence/tracing/tracingtest"
)

var errBoom = errors.New("boom")

const (
	stopFirst  = "stop first"
	stopSecond = "stop second"
	returnJob  = "return job"
)

func newTestApp(t *testing.T, opts ...Option) *App {
	t.Helper()

	app, err := New(
		append(
			[]Option{
				WithControlAddr(""),
				WithPushGatewayURL(""),
				WithPeer(&peer.Peer{AppName: "test", InstanceName: "test-1"}),
				WithTracingCollector(tracingtest.NewCollector()),
			},
			opts...,
		)...,
	)

	require.NoError(t, err)

	return app
}

type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) record(e string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.events = append(r.events, e)
}

func (r *recorder) stopFunc(name string, err error) StopFunc {
	return func(context.Context) error {
		r.record("stop " + name)

		return err
	}
}

func waitCtx(r *recorder, name string, err error) Component {
	return ComponentFunc(
		func(ctx context.Context) error {
			<-ctx.Done()
			r.record("done " + name)

			return err
		},
	)
}

func returnNow(r *recorder, name string, err error) Component {
	return ComponentFunc(
		func(context.Context) error {
			r.record("return " + name)

			return err
		},
	)
}

func TestRun(t *testing.T) {
	block := make(chan struct{})
	defer close(block)

	for _, tt := range []struct {
		name string

		haveComponents func(*recorder) map[string]Component
		haveCancel     bool
		haveTimeout    time.Duration

		wantErr    string
		wantEvents []string
	}{
		{
			name: "no component",
			wantEvents: []string{
				stopSecond,
				stopFirst,
			},
		},
		{
			name: "a component returning stops the others",
			haveComponents: func(r *recorder) map[string]Component {
				return map[string]Component{"job": returnNow(r, "job", nil)}
			},
			wantEvents: []string{
				returnJob,
				stopSecond,
				stopFirst,
			},
		},
		{
			name:       "the context cancellation stops the components",
			haveCancel: true,
			haveComponents: func(r *recorder) map[string]Component {
				return map[string]Component{
					"server": waitCtx(r, "server", context.Canceled),
				}
			},
			wantEvents: []string{
				"done server",
				stopSecond,
				stopFirst,
			},
		},
		{
			name: "the component errors are returned",
			haveComponents: func(r *recorder) map[string]Component {
				return map[string]Component{"job": returnNow(r, "job", errBoom)}
			},
			wantErr: "job failed: boom",
			wantEvents: []string{
				returnJob,
				stopSecond,
				stopFirst,
			},
		},
		{
			name:        "the shutdown times out",
			haveCancel:  true,
			haveTimeout: 10 * time.Millisecond,
			haveComponents: func(*recorder) map[string]Component {
				return map[string]Component{
					"stuck": ComponentFunc(
						func(context.Context) error {
							<-block

							return nil
						},
					),
				}
			},
			wantErr: "fx: shutdown timed out waiting for [stuck]",
			wantEvents: []string{
				stopSecond,
				stopFirst,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var (
				r   recorder
				app = newTestApp(t, WithShutdownTimeout(tt.haveTimeout))

				ctx, cancel = context.WithCancel(context.Background())
			)

			defer cancel()

			if tt.haveComponents != nil {
				for name, c := range tt.haveComponents(&r) {
					app.Add(name, c)
				}
			}

			app.OnStop(r.stopFunc("first", nil))
			app.OnStop(r.stopFunc("second", nil))

			if tt.haveCancel {
				cancel()
			}

			err := app.Run(ctx)

			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantEvents, r.events)
			assert.Error(t, app.Context().Err())
		})
	}
}

func TestRunTwice(t *testing.T) {
	app := newTestApp(t)

	require.NoError(t, app.Run(context.Background()))
	assert.ErrorIs(t, app.Run(context.Background()), errAlreadyRun)
}

func TestClose(t *testing.T) {
	var (
		r   recorder
		app = newTestApp(t)
	)

	app.OnStop(r.stopFunc("first", errBoom))
	app.OnStop(r.stopFunc("second", nil))

	require.EqualError(t, app.Close(), "boom")
	require.EqualError(t, app.Close(), "boom")
	assert.Equal(t, []string{stopSecond, stopFirst}, r.events)
}

func TestExec(t *testing.T) {
	testOptions := []Option{
		WithControlAddr(""),
		WithPushGatewayURL(""),
		WithTracingCollector(tracingtest.NewCollector()),
	}

	for _, tt := range []struct {
		name string

		haveSetupErr error

		wantErr    string
		wantEvents []string
	}{
		{
			name:       "success",
			wantEvents: []string{returnJob, "stop db"},
		},
		{
			name:         "the setup fails",
			haveSetupErr: errBoom,
			wantErr:      "cant set the app up: boom",
			wantEvents:   []string{"stop db"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var r recorder

			err := Exec(
				context.Background(),
				func(_ context.Context, app *App, _ NoConfig) error {
					app.OnStop(r.stopFunc("db", nil))
					app.Add("job", returnNow(&r, "job", nil))

					return tt.haveSetupErr
				},
				testOptions...,
			)

			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantEvents, r.events)
		})
	}
}

func TestTracingCollectorFunc(t *testing.T) {
	for _, tt := range []struct {
		name string

		haveOpts []Option

		wantErr    string
		wantTracer bool
	}{
		{
			name: "no collector",
		},
		{
			name: "built collector",
			haveOpts: []Option{
				WithTracingCollectorFunc(
					func(*peer.Peer) (collector.Collector, error) {
						return tracingtest.NewCollector(), nil
					},
				),
			},
			wantTracer: true,
		},
		{
			name: "failing collector",
			haveOpts: []Option{
				WithTracingCollectorFunc(
					func(*peer.Peer) (collector.Collector, error) { return nil, errBoom },
				),
			},
			wantErr: "cant build the tracing collector: boom",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, err := New(append([]Option{WithControlAddr("")}, tt.haveOpts...)...)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantTracer, app.Tracer() != tracing.NoopTracer)
		})
	}
}

func TestPeerFuncAndScope(t *testing.T) {
	var (
		seen *peer.Peer
		orig = &peer.Peer{AppName: "app", Environment: "development"}
	)

	app, err := New(
		WithControlAddr(""),
		WithPeer(orig),
		WithPeerFunc(
			func(p *peer.Peer) *peer.Peer {
				dup := *p
				dup.Environment = "staging"

				return &dup
			},
		),
		WithTracingCollectorFunc(
			func(p *peer.Peer) (collector.Collector, error) {
				seen = p

				return collector.NoopCollector, nil
			},
		),
		WithScope(stats.NoopScope),
	)

	require.NoError(t, err)
	assert.Equal(t, "staging", app.Peer().Environment)
	assert.Same(t, app.Peer(), seen)
	assert.Equal(t, "development", orig.Environment)
	assert.Equal(t, stats.NoopScope, app.Scope())
}
