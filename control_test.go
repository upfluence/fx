package fx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"
	"github.com/upfluence/stats"
)

const (
	okBody        = "ok\n"
	readinessPath = "/readiness"
)

func TestControlHandler(t *testing.T) {
	var (
		ok   = PingerFunc(func(context.Context) error { return nil })
		down = PingerFunc(func(context.Context) error { return errors.New("down") })
	)

	for _, tt := range []struct {
		name string

		haveChecks map[string]Pinger
		havePath   string

		wantStatus int
		wantBody   string
	}{
		{
			name:       "healthcheck",
			haveChecks: map[string]Pinger{"db": down},
			havePath:   "/healthcheck",
			wantStatus: http.StatusOK,
			wantBody:   okBody,
		},
		{
			name:       "readiness without checks",
			havePath:   readinessPath,
			wantStatus: http.StatusOK,
			wantBody:   okBody,
		},
		{
			name:       "readiness with passing checks",
			haveChecks: map[string]Pinger{"db": ok, "es": ok},
			havePath:   readinessPath,
			wantStatus: http.StatusOK,
			wantBody:   okBody,
		},
		{
			name:       "readiness with failing checks",
			haveChecks: map[string]Pinger{"es": down, "db": down, "cache": ok},
			havePath:   readinessPath,
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   "db: down\nes: down\n",
		},
		{
			name:       "pprof is off by default",
			havePath:   "/debug/pprof/",
			wantStatus: http.StatusNotFound,
			wantBody:   "404 page not found\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestApp(t)

			for name, p := range tt.haveChecks {
				app.Check(name, p)
			}

			h := app.ControlHandler()

			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.havePath, nil))

			body, err := io.ReadAll(rec.Result().Body)

			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantBody, string(body))
		})
	}
}

func TestControlHandlerServesMetricsAndPprof(t *testing.T) {
	app := newTestApp(t, WithDebug(true))

	h := app.ControlHandler()

	for _, path := range []string{"/metrics", "/debug/pprof/"} {
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		assert.Equal(t, http.StatusOK, rec.Code, path)
	}
}

func TestHandleControl(t *testing.T) {
	app := newTestApp(t)

	app.HandleControl(
		"/base",
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("base"))
			},
		),
	)

	rec := httptest.NewRecorder()

	app.ControlHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/base", nil))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "base", rec.Body.String())
}

type handlerCollector struct {
	*stats.StaticCollector
}

func (handlerCollector) Handler() http.Handler {
	return http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("metrics")) },
	)
}

func TestStatsCollector(t *testing.T) {
	for _, tt := range []struct {
		name          string
		haveCollector stats.Collector
		wantStatus    int
	}{
		{name: "collector serving the metrics", haveCollector: handlerCollector{stats.NewStaticCollector()}, wantStatus: http.StatusOK},
		{name: "collector not serving them", haveCollector: stats.NewStaticCollector(), wantStatus: http.StatusNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestApp(t, WithStatsCollector(tt.haveCollector), WithProjectName("fx-col"))

			app.Scope().Counter("calls").Inc()

			rec := httptest.NewRecorder()

			app.ControlHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}

	c := stats.NewStaticCollector()

	newTestApp(t, WithStatsCollector(c), WithProjectName("fx-col")).Scope().Counter("calls").Inc()

	assert.Equal(
		t,
		[]stats.Int64Snapshot{{Name: "fx_col_calls", Labels: map[string]string{}, Value: 1}},
		c.Get().Counters,
	)
}
