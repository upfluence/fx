package clifx

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/cfg/x/cli"
	"github.com/upfluence/errors"
	"github.com/upfluence/log/logtest"
	logrecord "github.com/upfluence/log/record"
	"github.com/upfluence/stats"
	"github.com/upfluence/tracing/record"

	"github.com/upfluence/fx"
	"github.com/upfluence/fx/fxtest"
)

const (
	toolName = "toolctl"
	getCmd   = "get"
	jobsCmd  = "jobs"
)

type jobsConfig struct {
	DryRun bool   `default:"true" flag:"dry-run"`
	Queue  string `flag:"queue"`
}

type providerConfig struct {
	Retries int `env:"CLIFX_TEST_RETRIES" flag:"retries" help:"Retries of the provider"`
}

var retries = fx.ProvideConfig(
	"Retrier",
	providerConfig{Retries: 3},
	func(_ context.Context, _ *fx.App, c providerConfig) (int, error) {
		return c.Retries, nil
	},
)

type result struct {
	Env, AppName string
	Config       jobsConfig
	Retries      int
	Scope        bool
}

type tool struct {
	runs    []result
	runErr  error
	rec     *fxtest.Recorder
	version string
}

func newTool(t *testing.T, runErr error) *tool {
	t.Helper()

	return &tool{runErr: runErr, rec: fxtest.NewRecorder(t)}
}

func (tl *tool) execute(t *testing.T, args ...string) (string, int, string) {
	t.Helper()

	var (
		stdout, stderr bytes.Buffer

		cmd = Command(
			func(ctx context.Context, cctx cli.CommandContext, app *fx.App, c jobsConfig) error {
				r, err := retries.Get(ctx, app)

				if err != nil {
					return err
				}

				tl.version = app.Peer().Version.String()
				tl.runs = append(
					tl.runs,
					result{
						Env:     app.Peer().Environment,
						AppName: app.Peer().AppName,
						Config:  c,
						Retries: r,
						Scope:   app.Scope() == stats.NoopScope,
					},
				)

				fmt.Fprint(cctx.Stdout, "done")

				return tl.runErr
			},
			WithShortHelp("list the jobs"),
		)
	)

	msg, code := NewApp(
		cli.SubCommand{
			Variable: "action",
			Commands: map[string]cli.Command{
				getCmd: cli.SubCommand{
					Variable: "entity",
					Commands: map[string]cli.Command{jobsCmd: cmd},
				},
			},
		},
		WithName(toolName),
		WithEnvironment("staging"),
		WithAppOptions(append(tl.rec.RecordOptions(), fx.WithConfigOf(retries))...),
		WithCLIOptions(cli.WithArgs(args), cli.WithStdout(&stdout), cli.WithStderr(&stderr)),
	).Execute(context.Background())

	return msg, code, stdout.String() + stderr.String()
}

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name string

		haveEnv  map[string]string
		haveArgs []string
		haveErr  error

		wantMsg  string
		wantCode int
		wantRuns []result
	}{
		{
			name:     "defaults",
			haveArgs: []string{getCmd, jobsCmd},
			wantRuns: []result{
				{Env: "staging", AppName: toolName, Config: jobsConfig{DryRun: true}, Retries: 3, Scope: true},
			},
		},
		{
			name:     "flags",
			haveArgs: []string{getCmd, jobsCmd, "--env", "production", "--no-dry-run", "--queue", "q", "--retries", "5"},
			wantRuns: []result{
				{Env: "production", AppName: toolName, Config: jobsConfig{Queue: "q"}, Retries: 5, Scope: true},
			},
		},
		{
			name:     "environment",
			haveEnv:  map[string]string{"ENV": "qa", "CLIFX_TEST_RETRIES": "7"},
			haveArgs: []string{getCmd, jobsCmd},
			wantRuns: []result{
				{Env: "qa", AppName: toolName, Config: jobsConfig{DryRun: true}, Retries: 7, Scope: true},
			},
		},
		{
			name:     "failure",
			haveArgs: []string{getCmd, jobsCmd},
			haveErr:  errors.New("boom"),
			wantMsg:  "job failed: boom",
			wantCode: 1,
			wantRuns: []result{
				{Env: "staging", AppName: toolName, Config: jobsConfig{DryRun: true}, Retries: 3, Scope: true},
			},
		},
		{
			name:     "help runs nothing",
			haveArgs: []string{getCmd, jobsCmd, "-h"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.haveEnv {
				t.Setenv(k, v)
			}

			tl := newTool(t, tt.haveErr)

			msg, code, _ := tl.execute(t, tt.haveArgs...)

			assert.Equal(t, tt.wantMsg, msg)
			assert.Equal(t, tt.wantCode, code)
			assert.Equal(t, tt.wantRuns, tl.runs)
		})
	}
}

func TestRecorded(t *testing.T) {
	tl := newTool(t, nil)

	_, code, _ := tl.execute(t, getCmd, jobsCmd)

	require.Equal(t, 0, code)

	spans := tl.rec.Spans()

	require.Len(t, spans, 1)
	assert.Equal(t, "toolctl.get.jobs", spans[0].Name)
	assert.Equal(t, record.KindConsumer, spans[0].Kind)

	// The routine records of a command are below the default threshold of
	// the logger.
	var lifecycle []logtest.Entry

	for _, e := range tl.rec.Logs() {
		e.Time = time.Time{}
		lifecycle = append(lifecycle, e)
	}

	assert.Equal(
		t,
		[]logtest.Entry{
			{Level: logrecord.Info, Message: "Service toolctl " + tl.version},
			{Level: logrecord.Info, Message: "Starting job"},
			{Level: logrecord.Info, Message: "job stopped"},
		},
		lifecycle,
	)

	// The metrics of a command are discarded.
	assert.Equal(t, stats.Snapshot{}, tl.rec.Metrics())
}

func TestHelp(t *testing.T) {
	tl := newTool(t, nil)

	_, code, out := tl.execute(t, getCmd, jobsCmd, "-h")

	require.Equal(t, 0, code)

	for _, want := range []string{
		"list the jobs",
		"FX.ControlAddr",
		"App.DryRun: bool (default: true)",
		"CLI.Env: string Environment of the resources used by the command (default: staging) (env: ENV, flag: --env)",
		"Retrier.Retries: integer Retries of the provider (default: 3)",
	} {
		assert.Contains(t, out, want)
	}
}
