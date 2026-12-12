package jobfx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"
	statsprom "github.com/upfluence/stats/prometheus"
	"github.com/upfluence/tracing"
	"github.com/upfluence/tracing/record"
	"github.com/upfluence/tracing/tracingtest"

	"github.com/upfluence/fx"
	"github.com/upfluence/fx/fxtest"
)

var errBoom = errors.New("boom")

const pushedCounter = "jobfx_test_pushed"

func TestExec(t *testing.T) {
	t.Parallel()

	var (
		now = time.Date(2026, time.December, 11, 0, 0, 0, 0, time.UTC)
		pe  = fxtest.Peer()
	)

	for _, tt := range []struct {
		name string

		haveErr  error
		haveOpts []Option

		wantName   string
		wantErr    error
		wantStatus record.Status
		wantEvents []string
	}{
		{
			name:     "success",
			wantName: pe.AppName,
		},
		{
			name:     "named job",
			haveOpts: []Option{WithName("migrator")},
			wantName: "migrator",
		},
		{
			name:       "failure",
			haveErr:    errBoom,
			wantName:   pe.AppName,
			wantErr:    errBoom,
			wantStatus: record.Status{Code: record.StatusError, Description: "job failed"},
			wantEvents: []string{"exception"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var (
				rec = fxtest.NewRecorder(t)
				ran bool
			)

			err := Exec(
				context.Background(),
				func(ctx context.Context, _ *fx.App, _ fx.NoConfig) error {
					ran = true

					assert.True(t, tracing.SpanFromContext(ctx).IsRecording())

					return tt.haveErr
				},
				append(
					[]Option{
						WithAppOptions(
							append(
								rec.Options(),
								fx.WithTracerOptions(
									tracing.WithIDGenerator(tracingtest.NewIDGenerator()),
									tracing.WithClock(tracingtest.NewClock(now)),
								),
							)...,
						),
					},
					tt.haveOpts...,
				)...,
			)

			require.ErrorIs(t, err, tt.wantErr)
			assert.True(t, ran)

			spans := rec.Spans()

			require.Len(t, spans, 1)

			var events []string

			for _, e := range spans[0].Events {
				events = append(events, e.Name)
			}

			assert.Equal(t, tt.wantEvents, events)

			spans[0].Events = nil

			assert.Equal(
				t,
				record.Span{
					Name: tt.wantName,
					Kind: record.KindConsumer,
					SpanContext: record.SpanContext{
						TraceID:    tracingtest.TraceID(1),
						SpanID:     tracingtest.SpanID(1),
						TraceFlags: record.FlagsSampled,
					},
					StartTime: now,
					EndTime:   now,
					Status:    tt.wantStatus,
					Resource: []record.Attribute{
						record.String("service.namespace", pe.ProjectName),
						record.String("service.name", pe.AppName),
						record.String("service.instance.id", pe.InstanceName),
						record.String("deployment.environment", pe.Environment),
					},
				},
				spans[0],
			)
		})
	}
}

type pushRecorder struct {
	mu    sync.Mutex
	paths []string
	body  []byte
}

func (r *pushRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)

	r.mu.Lock()
	defer r.mu.Unlock()

	r.paths = append(r.paths, req.Method+" "+req.URL.Path)
	r.body = body

	w.WriteHeader(http.StatusOK)
}

// The push gateway pushes the metrics of the Prometheus registry: the test
// can not run in parallel, the stats collector of Prometheus does not
// support registering a metric while gathering.
func TestExecPushGateway(t *testing.T) {
	pe := fxtest.Peer()

	for _, tt := range []struct {
		name string

		haveEnv map[string]string

		wantPaths []string
	}{
		{
			name:      "pushed once more at the end",
			wantPaths: []string{"PUT /metrics/job/" + pe.AppName + "/instance/" + pe.InstanceName},
		},
		{
			name:    "nothing pushed when the setting is empty",
			haveEnv: map[string]string{"PUSH_GATEWAY_URL": ""},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var (
				push pushRecorder
				srv  = httptest.NewServer(&push)
				rec  = fxtest.NewRecorder(t)
			)

			defer srv.Close()

			err := Exec(
				context.Background(),
				func(_ context.Context, app *fx.App, _ fx.NoConfig) error {
					app.Scope().RootScope().Counter(pushedCounter).Inc()

					return nil
				},
				WithAppOptions(
					slices.Concat(
						rec.Options(),
						[]fx.Option{
							fxtest.Env(tt.haveEnv),
							fx.WithStatsCollector(statsprom.DefaultCollector),
							fx.WithPushGatewayURL(srv.URL),
						},
					)...,
				),
			)

			require.NoError(t, err)

			push.mu.Lock()
			defer push.mu.Unlock()

			assert.Equal(t, tt.wantPaths, push.paths)

			if len(tt.wantPaths) > 0 {
				assert.Contains(t, string(push.body), pushedCounter)
			}
		})
	}
}
