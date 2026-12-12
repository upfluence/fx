// Package clifx is the stack of the command line tools, built on
// github.com/upfluence/cfg/x/cli:
//
//	var indexCmd = clifx.Command(
//		func(ctx context.Context, cctx cli.CommandContext, app *fx.App, c indexConfig) error {
//			store, err := deps.Store.Get(ctx, app)
//			...
//		},
//		clifx.WithShortHelp("create a new index version"),
//	)
//
//	func main() {
//		clifx.Main(
//			cli.SubCommand{Commands: map[string]cli.Command{"index": indexCmd}},
//			clifx.WithName("orderctl"),
//			clifx.WithEnvironment("staging"),
//		)
//	}
//
// Each command runs in its own App, built when it runs: printing the help
// opens no connection. The command is run as a job, see jobfx: its context
// is canceled by SIGINT and SIGTERM, and its error is printed by cli.
//
// The App of a command is identified by the name of the tool, and by the
// environment given by --env or ENV. The metrics are discarded, and the
// components log their routine records at the info level, below the default
// threshold of the logger: set LOGGER_LEVEL=info to see them.
package clifx

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/upfluence/cfg/x/cli"
	"github.com/upfluence/errors"
	"github.com/upfluence/log/record"
	"github.com/upfluence/pkg/v2/peer"
	"github.com/upfluence/stats"

	"github.com/upfluence/fx"
	"github.com/upfluence/fx/jobfx"
)

const cliConfigName = "CLI"

// CommandFunc runs a command, T is its configuration, see fx.Main. The
// output of the command is written to cctx.Stdout.
type CommandFunc[T any] func(context.Context, cli.CommandContext, *fx.App, T) error

// Option configures a command, or all the commands of a tool when given to
// Main.
type Option func(*options)

type options struct {
	name      string
	env       string
	shortHelp string
	longHelp  string

	appOptions []fx.Option
	cliOptions []cli.Option
}

func newOptions(opts []Option) options {
	o := options{name: filepath.Base(os.Args[0])}

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// WithName sets the name of the tool: the name of the cli.App and the
// identity of the Apps of its commands. Default is the name of the binary.
func WithName(name string) Option {
	return func(o *options) { o.name = name }
}

// WithEnvironment sets the default environment of the commands, overridden
// by --env and ENV. Default is the environment of peer.FromEnv.
func WithEnvironment(env string) Option {
	return func(o *options) { o.env = env }
}

// WithProjectName sets the project of the commands, see fx.WithProjectName.
func WithProjectName(name string) Option {
	return WithAppOptions(fx.WithProjectName(name))
}

// WithAppOptions configures the Apps of the commands.
func WithAppOptions(opts ...fx.Option) Option {
	return func(o *options) {
		o.appOptions = append(slices.Clone(o.appOptions), opts...)
	}
}

// WithCLIOptions configures the cli.App built by Main and NewApp.
func WithCLIOptions(opts ...cli.Option) Option {
	return func(o *options) {
		o.cliOptions = append(slices.Clone(o.cliOptions), opts...)
	}
}

// WithShortHelp sets the description of a command listed by the help of
// its parent.
func WithShortHelp(help string) Option {
	return func(o *options) { o.shortHelp = help }
}

// WithLongHelp sets the description of a command printed by its help.
// Default is the short help.
func WithLongHelp(help string) Option {
	return func(o *options) { o.longHelp = help }
}

type cliConfig struct {
	Env string `env:"ENV" flag:"env" help:"Environment of the resources used by the command"`
}

// fxOptions returns the options of the App of a command, c is filled with
// its configuration.
func (o options) fxOptions(c *cliConfig) []fx.Option {
	return slices.Concat(
		[]fx.Option{
			fx.WithControlAddr(""),
			fx.WithScope(stats.NoopScope),
			fx.WithDefaultLogLevel(record.Info),
			fx.WithConfig(cliConfigName, c),
			fx.WithPeerFunc(
				func(p *peer.Peer) *peer.Peer {
					dup := *p

					dup.AppName = o.name
					dup.InstanceName = o.name

					if c.Env != "" {
						dup.Environment = c.Env
					}

					return &dup
				},
			),
		},
		o.appOptions,
	)
}

// command is a leaf command. Main gives it the options of the tool and its
// path, so it is a pointer.
type command[T any] struct {
	fn     CommandFunc[T]
	own    []Option
	shared []Option
	path   []string
}

// Command builds a leaf command running fn in its own App. Its help lists
// the configuration T, the settings of the App and the configurations
// registered with fx.WithConfigOf, with their defaults.
func Command[T any](fn CommandFunc[T], opts ...Option) cli.Command {
	return &command[T]{fn: fn, own: opts}
}

func (c *command[T]) options() options {
	return newOptions(slices.Concat(c.shared, c.own))
}

func (c *command[T]) setShared(opts []Option, path []string) {
	c.shared = opts
	c.path = path
}

func (c *command[T]) help() (cli.EnhancedHelp, error) {
	var (
		o  = c.options()
		cc = cliConfig{Env: o.env}
	)

	v, err := fx.ConfigStruct[T](o.fxOptions(&cc)...)

	if err != nil {
		return cli.EnhancedHelp{}, errors.WithStack(err)
	}

	long := o.longHelp

	if long == "" {
		long = o.shortHelp
	}

	return cli.EnhancedHelp{Short: o.shortHelp, Long: long, Config: v}, nil
}

func (c *command[T]) WriteHelp(w io.Writer, opts cli.IntrospectionOptions) (int, error) {
	h, err := c.help()

	if err != nil {
		return 0, err
	}

	n, err := h.WriteHelp(w, opts)

	return n, errors.WithStack(err)
}

func (c *command[T]) WriteSynopsis(w io.Writer, opts cli.IntrospectionOptions) (int, error) {
	h, err := c.help()

	if err != nil {
		return 0, err
	}

	n, err := h.WriteSynopsis(w, opts)

	return n, errors.WithStack(err)
}

func (c *command[T]) Run(ctx context.Context, cctx cli.CommandContext) error {
	var (
		o  = c.options()
		cc = cliConfig{Env: o.env}

		name = o.name
	)

	if len(c.path) > 0 {
		name = strings.Join(c.path, ".")
	}

	return errors.WithStack(
		jobfx.Exec(
			ctx,
			func(ctx context.Context, app *fx.App, cfg T) error {
				return c.fn(ctx, cctx, app, cfg)
			},
			jobfx.WithName(name),
			jobfx.WithAppOptions(
				append(
					[]fx.Option{fx.WithConfigurator(cctx.Configurator)},
					o.fxOptions(&cc)...,
				)...,
			),
		),
	)
}

type sharer interface {
	setShared([]Option, []string)
}

// share gives opts to the commands built by Command in the tree of cmd.
func share(cmd cli.Command, opts []Option, path []string) {
	switch c := cmd.(type) {
	case cli.SubCommand:
		for key, sub := range c.Commands {
			share(sub, opts, append(slices.Clone(path), key))
		}
	case cli.ArgumentCommand:
		share(c.Command, opts, path)
	case sharer:
		c.setShared(opts, path)
	}
}

// NewApp builds the cli.App running the commands of cmd. The options are
// given to every command built by Command in its tree.
func NewApp(cmd cli.Command, opts ...Option) *cli.App {
	o := newOptions(opts)

	share(cmd, opts, []string{o.name})

	return cli.NewApp(
		append(
			[]cli.Option{cli.WithName(o.name), cli.WithCommand(cmd)},
			o.cliOptions...,
		)...,
	)
}

// Main runs the tool, see NewApp, and exits the process.
func Main(cmd cli.Command, opts ...Option) {
	NewApp(cmd, opts...).Run(context.Background())
}
