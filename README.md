# fx

Standard `main` functions for the upfluence applications.

`fx.App` owns the building blocks every application rebuilds by hand today:
its identity, its configuration, the logger, the stats scope, the tracer,
and the health checks and metrics endpoints. They are built once, wired
together, and released in order when the process stops. There is no
reflection in the dependencies: everything is typed and built on first use.

The core depends on none of the transport and discovery libraries. They
ship their own components on `fx`, e.g. a Thrift client provider or a
tracing collector, and their own stacks, e.g. for the HTTP servers or the
AMQP consumers. A stack builds the App for a kind of program and runs its
lifecycle; `fx` ships two of them:

| Package | Programs |
|---|---|
| `github.com/upfluence/fx/jobfx` | Cron jobs and other programs running once |
| `github.com/upfluence/fx/clifx` | Command line tools, on `cfg/x/cli` |

## HTTP server

A stack wraps `fx.Main`, the setup function building the server of its kind
of program and registering it as a component of the App. Without one, an
HTTP server is:

```go
func main() {
	fx.Main(
		func(ctx context.Context, app *fx.App, c config) error {
			mux := http.NewServeMux()

			mux.Handle("/orders", orders.NewHandler(...))
			app.MountControl(mux)

			app.AddHTTPServer("http", &http.Server{Addr: c.Addr, Handler: mux})

			return nil
		},
		fx.WithControlAddr(""),
	)
}
```

The control endpoints are then served on the port of the application, so
the probes and the scraping need no other port.

## Job

```go
func main() {
	jobfx.Main(
		func(ctx context.Context, app *fx.App, _ fx.NoConfig) error {
			db, err := deps.DB.Get(ctx, app)

			if err != nil {
				return err
			}

			return watcher.New(db).Sync(ctx)
		},
	)
}
```

The job is the root span of a trace, a consumer span so that the default
sampler lets it start one. There is no control server by default:
when `PUSH_GATEWAY_URL` is set, as it is for the cron jobs of the cluster, the
metrics are pushed to that gateway every 15 seconds and once more when the
job ends, after the stop functions ran. Nothing is pushed when it is empty.

## Configuration

The last argument of the setup function is the configuration of the
application, a struct read from the environment and the flags by
[`cfg`](https://github.com/upfluence/cfg) before anything else happens. Its
type is inferred from the setup function, use `fx.NoConfig` when there is
none.

```go
type config struct {
	Exchange string `env:"INDEXER_EXCHANGE" default:"influencer-indexer"`
	Queue    string `env:"INDEXER_QUEUE"`
	QOS      int    `env:"INDEXER_QOS"      default:"1"`
	Token    string `env:"API_TOKEN"        required:"true"`
}

func main() {
	fx.Main(
		func(ctx context.Context, app *fx.App, c config) error {
			if c.Queue == "" {
				c.Queue = "indexer-" + app.Peer().Environment
			}

			...
		},
	)
}
```

- Static defaults come from the `default` tags, the defaults depending on
  the App are set by the setup function.
- Defaults built by a function, e.g. of a type of another package, are given
  with `fx.WithConfigDefault(config{Pool: pool.DefaultConfig()})`:
  the configuration starts from that value, the tags, the environment and
  the flags apply over it. Its type must be `T`, which `fx` checks before
  anything is built.
- A missing `required` field fails before any connection is opened.
- `-h` prints the configuration of the application and the settings of the
  App, then exits.

The settings of the App (`CONTROL_ADDR`, `DEBUG`, ...) are read by the same
call: the options of the code give their default values, the environment
and the flags override them.

### Component configuration

Every setting is read by that single call, so that `-h` lists all of them
and a missing `required` field fails before anything starts. There are
three ways to declare one:

| Who | How |
|---|---|
| The application | The configuration `T` of its setup function |
| A component acting before the setup, e.g. an option building the tracing collector | `fx.WithConfig(name, &c)`: `c` is filled before the App is built |
| A provider | `fx.ProvideConfig(name, defaults, fn)`, registered by the main with `fx.WithConfigOf` |

```go
var TypedClient = fx.ProvideConfig(
	"ESClient",
	ClientConfig{},
	func(ctx context.Context, app *fx.App, c ClientConfig) (*elasticsearch.TypedClient, error) {
		return NewTypedClient(ctx, app.Peer().ProjectName, app.Peer().Environment, c)
	},
)

fx.Main(setup, fx.WithConfigOf(deps.TypedClient))
```

The name groups the fields in the help (`ESClient.EnableInfo`) and must be
an exported identifier, unique, `FX` and `App` being reserved. No prefix is
added to the environment variables and the flags. A provider not
registered with `fx.WithConfigOf` still reads its configuration, when it is
built, but it is not listed by `-h`. `fx.New` reads no configuration: the
registered ones keep their defaults.

`fx.Options(opts...)` groups the options of a component into one.

## Command line tools

```go
var jobsCmd = clifx.Command(
	func(ctx context.Context, cctx cli.CommandContext, app *fx.App, c jobsConfig) error {
		db, err := deps.DB.Get(ctx, app)
		...
	},
	clifx.WithShortHelp("retrieve the statuses of the jobs"),
)

func main() {
	clifx.Main(
		cli.SubCommand{Commands: map[string]cli.Command{"jobs": jobsCmd}},
		clifx.WithName("orderctl"),
		clifx.WithEnvironment("staging"),
		clifx.WithAppOptions(fx.WithConfigOf(deps.TypedClient)),
	)
}
```

- Each command runs as a job in its own App, built when it runs: the help
  and the commands not run open no connection.
- The options given to `clifx.Main` apply to every command of the tree,
  the ones given to `clifx.Command` to that command only.
- The App is identified by the name of the tool and by the environment of
  `--env` or `ENV`, `WithEnvironment` giving the default.
- The help of a command lists its configuration, `CLI.Env`, the settings of
  the App and the registered configurations.
- The metrics are discarded, and the components log their routine records
  at the info level, hidden unless `LOGGER_LEVEL=info`.

## Component log levels

The components log their routine records, e.g. a successful Thrift call, at
a level the App gives them, below which the logger threshold (`LOGGER_LEVEL`)
can hide them. The errors keep their own level.

The `fx` component logs the lifecycle of the App: the components starting
and stopping. The components of the other libraries declare their own names,
e.g. `thrift.client` and `thrift.server`.

- `fx.WithDefaultLogLevel(lvl)` sets the level of every component, notice by
  default, info for `clifx`.
- `fx.WithComponentLogLevel(name, lvl)` sets the level of a component and of
  its sub components: `thrift` covers `thrift.client` and `thrift.server`.
- `LOG_LEVELS=thrift.client=info,fx=warning` overrides both.
- A component reads its level with `app.ComponentLogLevel(name)`, or
  `app.LookupComponentLogLevel(name)` to pick its own default.

## Shared dependencies

Declare the dependencies shared by the programs of a project once, in a
package of the project. Each one is built once per App, on its first use:

```go
// order-api/internal/deps
var DB = fx.Provide(
	func(ctx context.Context, app *fx.App) (*sql.DB, error) {
		db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))

		if err != nil {
			return nil, errors.Wrap(err, "cant open the db")
		}

		app.OnStopClose(db)
		app.Check("db", fx.PingerFunc(db.PingContext))

		return db, nil
	},
)
```

`fx.Supply(provider, v)` makes a provider return `v` for the App instead of
building it, e.g. to give a fake to the code under test.

## Testing

`fxtest.New` builds a hermetic App, closed when the test ends:

- its configuration is read from the default struct tags and from
  `fxtest.Env(map[string]string{...})` only, never from the environment or
  the flags of the process, so the tests can run in parallel;
- it serves no control endpoint and pushes no metric;
- its identity is `fxtest.Peer()` (`fxtest` app and project, `test`
  environment);
- its logs, metrics and spans are kept by a `Recorder`.

```go
func TestStore(t *testing.T) {
	app, rec := fxtest.New(
		t,
		fx.Supply(deps.DB, fakeDB),
		fx.WithComponentLogLevel("store", record.Info),
	)

	store, err := deps.Store.Get(context.Background(), app)

	require.NoError(t, err)

	// ... use the store

	logs := rec.Logs()

	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Message, "order created")
	assert.Equal(t, wantCounters, rec.Metrics().Counters)
}
```

| Recorder | Description |
|---|---|
| `Logs()` | The records logged, as `logtest.Entry`, in order; they are also written to `t.Log` |
| `Metrics()` | A `stats.Snapshot` of the metrics, sorted by name and labels; read it once the work is done |
| `Spans()` | The spans ended; only the traces started by an entry point (a server or consumer span) are sampled |
| `Options()` | The options of `fxtest.New`, to give to a stack, e.g. `jobfx.WithAppOptions(rec.Options()...)` |
| `RecordOptions()` | The logger, stats and tracing options only, for a stack reading its configuration itself, e.g. `clifx` |

`fxtest.Start` runs a stack in the background until it is ready, and stops
it when the test ends, failing the test if it returns an error. The function
it returns stops it sooner, e.g. to assert the spans of the requests served,
which end once they are answered:

```go
rec := fxtest.NewRecorder(t)

stop := fxtest.Start(
	t,
	func(ctx context.Context) error {
		return fx.Exec(ctx, setup, append(rec.Options(), fx.WithControlAddr(addr))...)
	},
	fxtest.HTTPReady("http://"+addr+"/healthcheck"),
)

// ... send requests

stop()

spans := rec.Spans()
```

The recorder only sees what goes through the App: the components logging,
measuring and tracing with `app.Logger()`, `app.Scope()` and `app.Tracer()`,
not the code using the global loggers or the Prometheus registry directly.
Two things are still global, and keep a test from running in parallel with
the others:

- the push gateway pushes the metrics of the Prometheus registry, set with
  `fx.WithStatsCollector(prometheus.DefaultCollector)`;
- `app.RegisterContextExtractor` adds its fields to the global logger of
  `pkg/v2`.

## The App

| Method | Description |
|---|---|
| `Peer()` | Identity of the application, `peer.FromEnv()` by default |
| `Logger()` | The logger set by `WithLogger`, the global one by default, adding the trace and span IDs of a context |
| `Scope()` | Stats scope prefixed with the project name (`order_api` for `order-api`), registered in the collector set by `WithStatsCollector`, Prometheus by default, exported on `/metrics` |
| `Tracer()` | Sends the spans to the collector set by `WithTracingCollector(Func)`, no-op otherwise |
| `Context()` | Canceled when the App is closed, for the background work of long lived resources |
| `Add(name, c)` | Registers a component, a long running part of the application |
| `AddHTTPServer(name, srv)` | Registers a component serving an `http.Server`, shut down gracefully |
| `OnStop(fn)`, `OnStopClose(c)` | Releases a resource when the App stops |
| `Check(name, p)` | Registers a readiness check |
| `HandleControl(pattern, h)` | Serves a component endpoint with the control endpoints |
| `MountControl(mux)` | Mounts the control endpoints on another server |
| `WhitelistErrorTags(tags...)` | Whitelists tags of the errors sent to the error logger |
| `ComponentLogLevel(name)` | Level of the routine records of a component, see above |
| `RegisterContextExtractor(ce)` | Adds the fields extracted from a context to the log records |

## Project name

`app.Peer().ProjectName` names the project of the application. It finds its
resources (e.g. the database registered for the project) and prefixes its
metrics. The first of these that is set wins:

1. the `fx.WithProjectName` option;
2. the `PROJECT_NAME` environment variable;
3. the last element of the path of the main module, without its major
   version suffix: `order-api` for `github.com/acme/order-api`.

The project name of a peer given to `fx.WithPeer` is kept, unless
`fx.WithProjectName` is given too.

## Logging with pkg v1

`fx` logs with `pkg/v2`, and its error tags and context extractors (the
tracing IDs, the context of the Thrift calls and AMQP messages served) go
to the `pkg/v2` error logger and logger. An application still logging with
`pkg` v1 imports `compat/pkgv1` in its main to forward them to `pkg` v1 too:

```go
import _ "github.com/upfluence/fx/compat/pkgv1"
```

`compat/pkgv1` is its own module, `github.com/upfluence/fx/compat/pkgv1`, so
that `pkg` v1 is not a requirement of the applications that do not import it.

## Lifecycle

`fx.Main` and the stacks:

1. Read the configuration, then build the App.
2. Call the setup function. When it fails, the stop functions registered so
   far run and the process exits with status 1.
3. Run the components and the control server. The first component to
   return, or `SIGINT`/`SIGTERM`, stops the App: the context of the
   components is canceled and they are given the shutdown timeout (30s) to
   return. A second signal kills the process.
4. Run the stop functions in the reverse order of their registration, within
   the stop timeout (30s), then push the metrics and flush the spans.

Any error exits the process with status 1, after it is logged and sent to
the error logger.

## Control endpoints

Served on `CONTROL_ADDR` (default `:6060`), or mounted by a stack on the
server of the application with `app.MountControl`.

| Path | Description |
|---|---|
| `/healthcheck` | Liveness, always succeeds |
| `/readiness` | Runs the checks, 503 with the failing ones |
| `/metrics` | Prometheus metrics |
| `/debug/pprof/` | Profiles, when `DEBUG=true` |
| `HandleControl` | The endpoints registered by the components |

## Environment

Each setting is also a flag, e.g. `--control-addr`.

| Variable | Description |
|---|---|
| `ENV`, `APP_NAME`, `UNIT_NAME` | Identity, read by `peer.FromEnv` |
| `PROJECT_NAME` | Project name, see above |
| `CONTROL_ADDR` | Address of the control server, default `:6060`, empty for `jobfx` |
| `DEBUG` | Serves the pprof endpoints |
| `PUSH_GATEWAY_URL` | Pushes the metrics to a Prometheus push gateway, nothing is pushed when empty |
| `SHUTDOWN_TIMEOUT`, `STOP_TIMEOUT`, `CHECK_TIMEOUT` | Timeouts of the lifecycle, see above |
| `LOGGER_LEVEL` | Level of the logger |
| `LOG_LEVELS` | Levels of the routine records of the components, see above |
