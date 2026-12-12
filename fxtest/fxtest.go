// Package fxtest tests the applications and the components built on fx:
//
//	app, rec := fxtest.New(t, fx.Supply(deps.DB, fakeDB))
//
//	store, err := deps.Store.Get(ctx, app)
//	...
//	assert.Equal(t, wantCounters, rec.Metrics().Counters)
//
// The Apps are hermetic: they read their configuration from Env only, serve
// nothing, push nothing, and their logs, metrics and spans are recorded by a
// Recorder instead of the global logger and Prometheus registry. The
// components logging and measuring through the App are recorded too, not the
// code using the global loggers directly.
package fxtest

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/upfluence/fx"
)

const (
	readyTimeout = 5 * time.Second
	stopTimeout  = 10 * time.Second
	pollInterval = 10 * time.Millisecond
)

// New builds a hermetic App configured by the options of a new recorder,
// then opts, see Recorder.Options. It is closed when the test ends, the
// test fails if it can not be built.
func New(t testing.TB, opts ...fx.Option) (*fx.App, *Recorder) {
	t.Helper()

	rec := NewRecorder(t)

	app, err := fx.New(slices.Concat(rec.Options(), opts)...)

	if err != nil {
		t.Fatalf("fxtest: cant build the app: %v", err)
	}

	t.Cleanup(
		func() {
			if err := app.Close(); err != nil {
				t.Errorf("fxtest: cant close the app: %v", err)
			}
		},
	)

	return app, rec
}

// Start runs run in the background, e.g. the Exec function of a stack, and
// returns once ready returns true. The returned function cancels the
// context of run and waits for it to return, e.g. to assert what the App did
// once stopped; it is called when the test ends otherwise. The test fails if
// run returns an error then, or if it does not return or become ready in
// time.
func Start(t testing.TB, run func(context.Context) error, ready func(context.Context) bool) func() {
	t.Helper()

	var (
		errc = make(chan error, 1)
		once sync.Once

		ctx, cancel = context.WithCancel(context.Background())
	)

	go func() { errc <- run(ctx) }()

	stop := func() {
		once.Do(
			func() {
				cancel()

				select {
				case err := <-errc:
					if err != nil {
						t.Errorf("fxtest: the app failed: %v", err)
					}
				case <-time.After(stopTimeout):
					t.Errorf("fxtest: the app did not stop within %v", stopTimeout)
				}
			},
		)
	}

	t.Cleanup(stop)

	deadline := time.Now().Add(readyTimeout)

	for !ready(ctx) {
		select {
		case err := <-errc:
			errc <- err

			t.Fatalf("fxtest: the app stopped before being ready: %v", err)
		default:
		}

		if time.Now().After(deadline) {
			t.Fatalf("fxtest: the app was not ready within %v", readyTimeout)
		}

		time.Sleep(pollInterval)
	}

	return stop
}

// HTTPReady returns a readiness function, for Start, succeeding once url
// answers 200, e.g. the /healthcheck endpoint of the App. It keeps no
// connection open: the HTTP server of the App would wait for it to stop.
func HTTPReady(url string) func(context.Context) bool {
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	return func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)

		if err != nil {
			return false
		}

		resp, err := client.Do(req)

		if err != nil {
			return false
		}

		_ = resp.Body.Close()

		return resp.StatusCode == http.StatusOK
	}
}
