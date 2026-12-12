package fx

import (
	"os"
	"runtime/debug"
	"slices"
	"syscall"
	"time"

	"github.com/upfluence/cfg"
	"github.com/upfluence/log"
	"github.com/upfluence/log/record"
	"github.com/upfluence/pkg/v2/peer"
	"github.com/upfluence/stats"
	"github.com/upfluence/tracing"
	"github.com/upfluence/tracing/collector"
)

const (
	defaultControlAddr  = ":6060"
	defaultTimeout      = 30 * time.Second
	defaultCheckTimeout = 5 * time.Second
)

// settings are the settings of the App read by Exec from the environment
// and the flags. The options give their default values.
type settings struct {
	ControlAddr     string        `env:"CONTROL_ADDR"     flag:"control-addr"     help:"Address of the control server, empty to disable it"`
	Debug           bool          `env:"DEBUG"            flag:"debug"            help:"Serve the pprof endpoints"`
	PushGatewayURL  string        `env:"PUSH_GATEWAY_URL" flag:"push-gateway-url" help:"URL of the Prometheus push gateway receiving the metrics"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" flag:"shutdown-timeout" help:"Time given to the components to stop, 0 for no limit"`
	StopTimeout     time.Duration `env:"STOP_TIMEOUT"     flag:"stop-timeout"     help:"Time given to the stop functions, 0 for no limit"`
	CheckTimeout    time.Duration `env:"CHECK_TIMEOUT"    flag:"check-timeout"    help:"Time given to the readiness checks"`

	LogLevels map[string]LogLevel `env:"LOG_LEVELS" flag:"log-levels" help:"Levels of the routine records of components, e.g. thrift.client=info,fx=warning"`
}

// Option configures an App.
type Option func(*options)

type options struct {
	settings

	peer         *peer.Peer
	peerFuncs    []func(*peer.Peer) *peer.Peer
	projectName  string
	scope        stats.Scope
	statsCol     stats.Collector
	logger       log.Logger
	signals      []os.Signal
	configurator cfg.Configurator

	collector     func(*peer.Peer) (collector.Collector, error)
	tracerOptions []tracing.TracerOption

	defaultLogLevel    record.Level
	componentLogLevels map[string]record.Level

	configs         []namedConfig
	providerConfigs map[*providerConfig]any
	errs            []error

	configDefault any

	supplied map[any]any
}

func defaultOptions() options {
	return options{
		settings: settings{
			ControlAddr:     defaultControlAddr,
			ShutdownTimeout: defaultTimeout,
			StopTimeout:     defaultTimeout,
			CheckTimeout:    defaultCheckTimeout,
		},
		signals:         []os.Signal{syscall.SIGINT, syscall.SIGTERM},
		defaultLogLevel: record.Notice,
	}
}

func newOptions(opts []Option) options {
	o := defaultOptions()

	for _, opt := range opts {
		opt(&o)
	}

	if o.peer == nil {
		o.peer = peer.FromEnv()

		if o.projectName == "" {
			o.projectName = defaultProjectName(os.LookupEnv, debug.ReadBuildInfo)
		}
	}

	if o.projectName != "" {
		p := *o.peer
		p.ProjectName = o.projectName
		o.peer = &p
	}

	if o.configurator == nil {
		o.configurator = cfg.NewDefaultConfigurator()
	}

	return o
}

// WithPeer sets the identity of the application. Default is peer.FromEnv().
func WithPeer(p *peer.Peer) Option {
	return func(o *options) { o.peer = p }
}

// WithPeerFunc adds a function changing the identity of the application
// once the configuration is read, e.g. to apply an environment given as a
// flag. The functions run in order, before the tracer and the stats scope
// are built, and must return a copy rather than change the peer given.
func WithPeerFunc(fn func(*peer.Peer) *peer.Peer) Option {
	return func(o *options) { o.peerFuncs = append(slices.Clone(o.peerFuncs), fn) }
}

// WithScope sets the stats scope of the application. Default is a scope of
// the stats collector, prefixed with the project name.
func WithScope(s stats.Scope) Option {
	return func(o *options) { o.scope = s }
}

// WithStatsCollector sets the collector of the metrics of the App: its scope
// and the components measuring through it register their metrics there.
// The /metrics endpoint serves it when it has a Handler() http.Handler
// method. Default is the Prometheus collector.
func WithStatsCollector(c stats.Collector) Option {
	return func(o *options) { o.statsCol = c }
}

// WithLogger sets the logger of the App, used by the App and the components
// logging through it. Default is the logger of pkg v2, as it is when used:
// the context extractors registered later apply.
func WithLogger(l log.Logger) Option {
	return func(o *options) { o.logger = l }
}

// WithProjectName sets the name of the project of the application, used to
// find its resources (e.g. its database) and to prefix its metrics. Default
// is the PROJECT_NAME environment variable or, when it is not set, the last
// element of the path of the main module, e.g. order-api for
// github.com/acme/order-api. The project name of a peer given to
// WithPeer is kept unless this option is given.
func WithProjectName(name string) Option {
	return func(o *options) { o.projectName = name }
}

// WithConfigurator sets the configurator reading the configuration. Default
// is cfg.NewDefaultConfigurator(): the environment and the flags.
func WithConfigurator(c cfg.Configurator) Option {
	return func(o *options) { o.configurator = c }
}

// WithControlAddr sets the default address of the control server serving
// the health checks, the metrics and the debug endpoints. An empty address
// disables it, the control endpoints can then be mounted on another server
// with App.MountControl. Default is ":6060", overridden by CONTROL_ADDR.
func WithControlAddr(addr string) Option {
	return func(o *options) { o.ControlAddr = addr }
}

// WithDebug mounts the pprof endpoints on the control server. Overridden by
// DEBUG.
func WithDebug(debug bool) Option {
	return func(o *options) { o.Debug = debug }
}

// WithPushGatewayURL pushes the metrics to a Prometheus push gateway, every
// 15 seconds and once more when the App stops. Overridden by
// PUSH_GATEWAY_URL.
func WithPushGatewayURL(url string) Option {
	return func(o *options) { o.PushGatewayURL = url }
}

// WithSignals sets the signals stopping the App. Default is SIGINT and
// SIGTERM.
func WithSignals(sigs ...os.Signal) Option {
	return func(o *options) { o.signals = sigs }
}

// WithShutdownTimeout bounds the time given to the components to return once
// the App is stopping. Zero means no limit. Default is 30 seconds,
// overridden by SHUTDOWN_TIMEOUT.
func WithShutdownTimeout(d time.Duration) Option {
	return func(o *options) { o.ShutdownTimeout = d }
}

// WithStopTimeout bounds the time given to the stop functions. Zero means no
// limit. Default is 30 seconds, overridden by STOP_TIMEOUT.
func WithStopTimeout(d time.Duration) Option {
	return func(o *options) { o.StopTimeout = d }
}

// WithCheckTimeout bounds the time given to the readiness checks. Default is
// 5 seconds, overridden by CHECK_TIMEOUT.
func WithCheckTimeout(d time.Duration) Option {
	return func(o *options) { o.CheckTimeout = d }
}

// WithTracingCollector sets the collector receiving the finished spans, it
// is closed when the App stops. Without a collector, the tracer is a no-op.
func WithTracingCollector(c collector.Collector) Option {
	return WithTracingCollectorFunc(
		func(*peer.Peer) (collector.Collector, error) { return c, nil },
	)
}

// WithTracingCollectorFunc sets the function building the collector
// receiving the finished spans, called once the configuration is read, e.g.
// by a component reading its settings with WithConfig. It receives the
// identity of the application, the App not being built yet. The collector is
// closed when the App stops.
func WithTracingCollectorFunc(fn func(*peer.Peer) (collector.Collector, error)) Option {
	return func(o *options) { o.collector = fn }
}

// WithTracerOptions adds options to the tracer, e.g. a sampler.
func WithTracerOptions(opts ...tracing.TracerOption) Option {
	return func(o *options) {
		o.tracerOptions = append(slices.Clone(o.tracerOptions), opts...)
	}
}
