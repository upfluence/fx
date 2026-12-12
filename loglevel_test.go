package fx

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/log/record"
	"github.com/upfluence/tracing/tracingtest"
)

const (
	thriftClient = "thrift.client"
	dbComponent  = "db"
)

type componentLevel struct {
	level record.Level
	set   bool
}

func TestComponentLogLevel(t *testing.T) {
	for _, tt := range []struct {
		name string

		haveEnv  map[string]string
		haveOpts []Option

		want map[string]componentLevel
	}{
		{
			name: "no level set",
			want: map[string]componentLevel{
				thriftClient: {level: record.Notice},
				dbComponent:  {level: record.Notice},
			},
		},
		{
			name: "default level and parent component",
			haveOpts: []Option{
				WithDefaultLogLevel(record.Info),
				WithComponentLogLevel("thrift", record.Debug),
			},
			want: map[string]componentLevel{
				thriftClient:        {level: record.Debug, set: true},
				"thrift.server.foo": {level: record.Debug, set: true},
				"thriftx":           {level: record.Info},
				dbComponent:         {level: record.Info},
			},
		},
		{
			name:    "the environment overrides the options",
			haveEnv: map[string]string{"LOG_LEVELS": "thrift.client=warning, db=Debug"},
			haveOpts: []Option{
				WithComponentLogLevel(thriftClient, record.Info),
				WithComponentLogLevel("thrift.server", record.Info),
			},
			want: map[string]componentLevel{
				thriftClient:    {level: record.Warning, set: true},
				"thrift.server": {level: record.Info, set: true},
				dbComponent:     {level: record.Debug, set: true},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.haveEnv {
				t.Setenv(k, v)
			}

			got := make(map[string]componentLevel)

			err := Exec(
				context.Background(),
				func(_ context.Context, app *App, _ NoConfig) error {
					for name := range tt.want {
						lvl, set := app.LookupComponentLogLevel(name)

						if !set {
							lvl = app.ComponentLogLevel(name)
						}

						assert.Equal(t, lvl, app.ComponentLogLevel(name))

						got[name] = componentLevel{level: lvl, set: set}
					}

					return nil
				},
				append(
					[]Option{
						WithControlAddr(""),
						WithPushGatewayURL(""),
						WithTracingCollector(tracingtest.NewCollector()),
					},
					tt.haveOpts...,
				)...,
			)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestComponentLogLevelInvalid(t *testing.T) {
	t.Setenv("LOG_LEVELS", "db=loud")

	err := Exec(
		context.Background(),
		func(context.Context, *App, NoConfig) error { return nil },
		WithControlAddr(""),
	)

	require.ErrorContains(t, err, `fx: unknown log level "loud"`)
}
