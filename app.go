// Package fx standardizes the main function of the upfluence applications.
//
// An App owns the building blocks shared by every application: its identity,
// its configuration, the logger, the stats scope, the tracer and a control
// server exposing the health checks and the metrics. They are built once,
// already wired together, and released in order when the application stops.
//
// The core depends on none of the transport and discovery libraries: they
// ship their own components, dependencies declared with Provide and
// options, e.g. a Thrift client provider. The stacks build an App for a kind
// of program, run a setup function given by the application, and manage the
// lifecycle of the process: jobfx and clifx here, the HTTP servers or the
// AMQP consumers in their own libraries.
package fx

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/upfluence/errors"
	"github.com/upfluence/log"
	logrecord "github.com/upfluence/log/record"
	pkglog "github.com/upfluence/pkg/v2/log"
	"github.com/upfluence/pkg/v2/peer"
	"github.com/upfluence/stats"
	statsprom "github.com/upfluence/stats/prometheus"
	"github.com/upfluence/tracing"
	"github.com/upfluence/tracing/collector"
	"github.com/upfluence/tracing/logextractor"
	"github.com/upfluence/tracing/record"

	"github.com/upfluence/fx/internal/logbackend"
)

var errAlreadyRun = errors.New("fx: the app was already run")

// StopFunc releases a resource when the App stops.
type StopFunc func(context.Context) error

// App holds the building blocks of an application and runs its lifecycle.
//
// The methods are safe for concurrent use. Add, AddHTTPServer and Check must
// be called before Run.
type App struct {
	opts options

	peer      *peer.Peer
	scope     stats.Scope
	tracer    tracing.Tracer
	collector collector.Collector
	exporter  io.Closer

	ctx    context.Context
	cancel context.CancelFunc

	mu         sync.Mutex
	started    bool
	components []namedComponent
	stops      []StopFunc
	checks     []check
	controls   []control
	values     map[any]*value
	logLevels  map[string]logrecord.Level

	closeOnce sync.Once
	closeErr  error
}

// New builds an App configured by the options only, Exec also reads the
// settings from the environment and the flags. It does not open any
// connection: the Thrift providers and the dependencies declared with
// Provide are built on their first use.
func New(opts ...Option) (*App, error) {
	o := newOptions(opts)

	if err := o.validate(); err != nil {
		return nil, err
	}

	return newApp(o)
}

func newApp(o options) (*App, error) {
	for _, fn := range o.peerFuncs {
		o.peer = fn(o.peer)
	}

	c := collector.NoopCollector

	if o.collector != nil {
		var err error

		c, err = o.collector(o.peer)

		if err != nil {
			return nil, errors.Wrap(err, "cant build the tracing collector")
		}
	}

	if o.statsCol == nil {
		o.statsCol = statsprom.DefaultCollector
	}

	app := App{
		opts:      o,
		peer:      o.peer,
		scope:     o.scope,
		tracer:    buildTracer(o, c),
		collector: c,
		values:    suppliedValues(o.supplied),
		logLevels: o.componentLevels(),
	}

	if app.scope == nil {
		app.scope = rootScope(o.statsCol, o.peer.ProjectName)
	}

	app.ctx, app.cancel = context.WithCancel(context.Background())

	if o.PushGatewayURL != "" {
		app.exporter = statsprom.NewExporter(
			app.Logger(),
			o.PushGatewayURL,
			o.peer.AppName,
			statsprom.WithGrouping("instance", o.peer.InstanceName),
		)
	}

	logbackend.RegisterContextExtractorOnce("tracing", logextractor.NewExtractor())

	return &app, nil
}

// rootScope prefixes the metrics with the name of the project, e.g.
// order_api for order-api.
func rootScope(c stats.Collector, project string) stats.Scope {
	s := stats.RootScope(c)

	if project == "" {
		return s
	}

	return s.Scope(strings.ReplaceAll(project, "-", "_"), nil)
}

func buildTracer(o options, c collector.Collector) tracing.Tracer {
	if c == collector.NoopCollector {
		return tracing.NoopTracer
	}

	opts := append(
		[]tracing.TracerOption{
			tracing.WithCollector(c),
			tracing.WithResource(resource(o.peer)...),
		},
		o.tracerOptions...,
	)

	return tracing.NewTracer(opts...)
}

func resource(p *peer.Peer) []record.Attribute {
	attrs := []record.Attribute{
		record.String("service.namespace", p.ProjectName),
		record.String("service.name", p.AppName),
		record.String("service.instance.id", p.InstanceName),
		record.String("deployment.environment", p.Environment),
	}

	if p.Version.Semantic.Valid() {
		attrs = append(
			attrs,
			record.String("service.version", p.Version.Semantic.String()),
		)
	}

	return attrs
}

// Peer returns the identity of the application.
func (a *App) Peer() *peer.Peer { return a.peer }

// Logger returns the logger of the application, see WithLogger, or else the
// logger of pkg v2 as it is at the time of the call: registering a context
// extractor replaces it. It adds the trace and span IDs of the context given
// to WithContext to the records.
func (a *App) Logger() log.Logger {
	if a.opts.logger != nil {
		return a.opts.logger
	}

	return pkglog.Logger
}

// WhitelistErrorTags whitelists tags of the errors sent to the error
// logger, by default the one of pkg v2. Import
// github.com/upfluence/fx/compat/pkgv1 to whitelist them in the error logger
// of pkg v1 too.
func (a *App) WhitelistErrorTags(tags ...string) {
	tags = slices.Clone(tags)

	logbackend.WhitelistTag(func(t string) bool { return slices.Contains(tags, t) })
}

// RegisterContextExtractor adds ce to the logger, by default the one of pkg
// v2: the records logged with a context carry its fields. Import
// github.com/upfluence/fx/compat/pkgv1 to add it to the logger of pkg v1
// too.
func (a *App) RegisterContextExtractor(ce log.ContextExtractor) {
	logbackend.RegisterContextExtractor(ce)
}

// Scope returns the stats scope of the application, prefixed with the name
// of its project and exported on the /metrics endpoint. The components keep
// the names of their metrics with Scope().RootScope().
func (a *App) Scope() stats.Scope { return a.scope }

// Tracer returns the tracer of the application.
func (a *App) Tracer() tracing.Tracer { return a.tracer }

// Context returns a context canceled once the App is closed, to bound the
// background work of the long lived resources.
func (a *App) Context() context.Context { return a.ctx }

// OnStop registers a function releasing a resource. The functions run in the
// reverse order of their registration when the App is closed, after the
// components returned: a resource is released before the ones it was built
// from.
func (a *App) OnStop(fn StopFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stops = append(a.stops, fn)
}

// OnStopClose registers the Close method of c as a stop function.
func (a *App) OnStopClose(c io.Closer) {
	a.OnStop(func(context.Context) error { return c.Close() })
}

// Close runs the stop functions, then flushes the metrics and the spans.
// It is called by Run, call it directly only when Run is not called, e.g.
// when the setup of the application failed. Later calls return the result
// of the first one.
func (a *App) Close() error {
	a.closeOnce.Do(func() { a.closeErr = a.close() })

	return a.closeErr
}

func (a *App) close() error {
	ctx, cancel := withTimeout(context.Background(), a.opts.StopTimeout)
	defer cancel()

	a.mu.Lock()
	stops := slices.Clone(a.stops)
	a.mu.Unlock()

	var errs []error

	for _, fn := range slices.Backward(stops) {
		if err := fn(ctx); err != nil {
			errs = append(errs, err)
		}
	}

	a.cancel()

	if a.exporter != nil {
		if err := a.exporter.Close(); err != nil {
			errs = append(errs, errors.Wrap(err, "cant close the stats exporter"))
		}
	}

	if err := a.collector.Close(); err != nil {
		errs = append(errs, errors.Wrap(err, "cant close the tracing collector"))
	}

	return errors.WrapErrors(errs)
}
