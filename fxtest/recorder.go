package fxtest

import (
	"testing"

	"github.com/upfluence/log"
	"github.com/upfluence/log/logtest"
	"github.com/upfluence/log/sink/multi"
	"github.com/upfluence/pkg/v2/peer"
	"github.com/upfluence/stats"
	"github.com/upfluence/tracing/logextractor"
	tracingrecord "github.com/upfluence/tracing/record"
	"github.com/upfluence/tracing/tracingtest"

	"github.com/upfluence/fx"
)

// Peer is the identity of the Apps of the tests.
func Peer() *peer.Peer {
	return &peer.Peer{
		AppName:      "fxtest",
		InstanceName: "fxtest-0",
		ProjectName:  "fxtest",
		Environment:  "test",
	}
}

// Recorder records what goes through the Apps it configures: the spans, the
// records logged and the metrics.
type Recorder struct {
	spans  *tracingtest.Collector
	stats  *stats.StaticCollector
	logs   *logtest.Sink
	logger log.Logger
}

// NewRecorder returns a recorder. The records logged are also written to
// t.Log, until the test ends.
func NewRecorder(t testing.TB) *Recorder {
	r := Recorder{
		spans: tracingtest.NewCollector(),
		stats: stats.NewStaticCollector(),
		logs:  logtest.NewSink(),
	}

	r.logger = logtest.WrapTestingLogger(
		t,
		log.WithSink(multi.NewSink(r.logs, logtest.NewTestingSink(t))),
		log.WithContextExtractor(logextractor.NewExtractor()),
	)

	return &r
}

// Options returns the options of a hermetic App recorded by r: no control
// server and no push gateway, Peer as identity, its configuration read by
// Env(nil), then RecordOptions. The metrics of the App scope are prefixed
// with fxtest.
func (r *Recorder) Options() []fx.Option {
	return append(
		[]fx.Option{
			fx.WithControlAddr(""),
			fx.WithPushGatewayURL(""),
			fx.WithPeer(Peer()),
			Env(nil),
		},
		r.RecordOptions()...,
	)
}

// RecordOptions returns the options recording the App: its logger, its
// stats collector and its tracing collector are the ones of r. Use them
// instead of Options for a stack reading its configuration itself, e.g. a
// command of clifx.
func (r *Recorder) RecordOptions() []fx.Option {
	return []fx.Option{
		fx.WithLogger(r.logger),
		fx.WithStatsCollector(r.stats),
		fx.WithTracingCollector(r.spans),
	}
}

// Logger returns the logger of the Apps recorded by r.
func (r *Recorder) Logger() log.Logger { return r.logger }

// Spans returns the spans ended, sorted by start time.
func (r *Recorder) Spans() []tracingrecord.Span { return r.spans.Spans() }

// Logs returns the records logged, in order. Their fields include the
// trace and span IDs of their context.
func (r *Recorder) Logs() []logtest.Entry { return r.logs.Entries() }

// Metrics returns the current value of the metrics, sorted by name and
// labels.
func (r *Recorder) Metrics() stats.Snapshot { return r.stats.Get() }
