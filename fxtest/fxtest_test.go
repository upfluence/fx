package fxtest_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"
	"github.com/upfluence/log/record"
	"github.com/upfluence/stats"
	"github.com/upfluence/tracing"
	"github.com/upfluence/tracing/logextractor"
	tracingrecord "github.com/upfluence/tracing/record"

	"github.com/upfluence/fx"
	"github.com/upfluence/fx/fxtest"
)

type clientConfig struct {
	Retries int `env:"FXTEST_RETRIES"`
}

var (
	client = fx.ProvideConfig(
		"Client",
		clientConfig{Retries: 3},
		func(_ context.Context, _ *fx.App, c clientConfig) (int, error) {
			return c.Retries, nil
		},
	)

	calls = fx.Provide(
		func(ctx context.Context, app *fx.App) (int, error) {
			retries, err := client.Get(ctx, app)

			return retries * 10, err
		},
	)
)

func TestNew(t *testing.T) {
	t.Setenv("FXTEST_RETRIES", "7")

	for _, tt := range []struct {
		name     string
		haveOpts []fx.Option
		want     int
	}{
		{name: "the process environment is not read", want: 30},
		{
			name:     "the environment given",
			haveOpts: []fx.Option{fxtest.Env(map[string]string{"FXTEST_RETRIES": "5"})},
			want:     50,
		},
		{name: "supplied", haveOpts: []fx.Option{fx.Supply(client, 1)}, want: 10},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, _ := fxtest.New(t, tt.haveOpts...)

			got, err := calls.Get(context.Background(), app)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRecorder(t *testing.T) {
	t.Parallel()

	app, rec := fxtest.New(t)

	ctx, span := app.Tracer().Start(
		context.Background(),
		"work",
		tracing.WithKind(tracingrecord.KindServer),
	)

	app.Logger().WithContext(ctx).WithError(errors.New("boom")).Warningf("failed %d", 2)
	app.Scope().Counter("calls").Inc()
	app.Scope().RootScope().CounterVector("rpc_calls", []string{"method"}).WithLabels("get").Add(3)
	span.End()

	spans := rec.Spans()

	require.Len(t, spans, 1)
	assert.Equal(t, "work", spans[0].Name)

	logs := rec.Logs()

	require.Len(t, logs, 1)
	assert.Equal(t, record.Warning, logs[0].Level)
	assert.Equal(t, "failed 2", logs[0].Message)
	traceID, ok := logs[0].Field(logextractor.TraceIDKey)

	assert.True(t, ok)
	assert.Equal(t, spans[0].SpanContext.TraceID.String(), traceID)
	require.Len(t, logs[0].Errs, 1)
	require.EqualError(t, logs[0].Errs[0], "boom")

	assert.Equal(
		t,
		[]stats.Int64Snapshot{
			{Name: "fxtest_calls", Labels: map[string]string{}, Value: 1},
			{Name: "rpc_calls", Labels: map[string]string{"method": "get"}, Value: 3},
		},
		rec.Metrics().Counters,
	)
}

func freePort(t *testing.T) int {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")

	require.NoError(t, err)

	port := l.Addr().(*net.TCPAddr).Port

	require.NoError(t, l.Close())

	return port
}

func TestStart(t *testing.T) {
	var (
		rec  = fxtest.NewRecorder(t)
		addr = fmt.Sprintf("127.0.0.1:%d", freePort(t))
	)

	stop := fxtest.Start(
		t,
		func(ctx context.Context) error {
			return fx.Exec(
				ctx,
				func(context.Context, *fx.App, fx.NoConfig) error { return nil },
				append(rec.Options(), fx.WithControlAddr(addr))...,
			)
		},
		fxtest.HTTPReady("http://"+addr+"/healthcheck"),
	)

	resp, err := http.Get("http://" + addr + "/readiness") //nolint:noctx

	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	stop()
	stop()

	var messages []string

	for _, l := range rec.Logs() {
		messages = append(messages, l.Message)
	}

	assert.Subset(t, messages, []string{"Starting control", "control stopped"})
}
