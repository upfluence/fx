package fx

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/tracing/tracingtest"
)

const testToken = "secret"

type testConfig struct {
	Queue string `default:"default-queue" env:"FX_TEST_QUEUE"`
	QOS   int    `default:"1"             env:"FX_TEST_QOS"`
	Token string `env:"FX_TEST_TOKEN"     required:"true"`
}

func TestExecConfig(t *testing.T) {
	for _, tt := range []struct {
		name string

		haveEnv map[string]string

		wantErr             string
		wantConfig          testConfig
		wantShutdownTimeout time.Duration
	}{
		{
			name:                "defaults",
			haveEnv:             map[string]string{"FX_TEST_TOKEN": testToken},
			wantConfig:          testConfig{Queue: "default-queue", QOS: 1, Token: testToken},
			wantShutdownTimeout: 2 * time.Second,
		},
		{
			name: "the environment overrides the defaults and the options",
			haveEnv: map[string]string{
				"FX_TEST_TOKEN":    testToken,
				"FX_TEST_QOS":      "5",
				"SHUTDOWN_TIMEOUT": "1s",
			},
			wantConfig:          testConfig{Queue: "default-queue", QOS: 5, Token: testToken},
			wantShutdownTimeout: time.Second,
		},
		{
			name:    "a required field is missing",
			wantErr: "cant read the configuration",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.haveEnv {
				t.Setenv(k, v)
			}

			var (
				gotConfig          testConfig
				gotShutdownTimeout time.Duration
			)

			err := Exec(
				context.Background(),
				func(_ context.Context, app *App, c testConfig) error {
					gotConfig = c
					gotShutdownTimeout = app.opts.ShutdownTimeout

					return nil
				},
				WithControlAddr(""),
				WithPushGatewayURL(""),
				WithShutdownTimeout(2*time.Second),
				WithTracingCollector(tracingtest.NewCollector()),
			)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantConfig, gotConfig)
			assert.Equal(t, tt.wantShutdownTimeout, gotShutdownTimeout)
		})
	}
}

type componentConfig struct {
	Enabled bool `env:"FX_TEST_COMPONENT_ENABLED"`
	Level   int  `env:"FX_TEST_COMPONENT_LEVEL"`
}

func TestWithConfig(t *testing.T) {
	t.Setenv("FX_TEST_COMPONENT_ENABLED", "true")

	var (
		c      = componentConfig{Level: 2}
		seenAt componentConfig
	)

	err := Exec(
		context.Background(),
		func(context.Context, *App, NoConfig) error {
			seenAt = c

			return nil
		},
		Options(
			WithControlAddr(""),
			WithPushGatewayURL(""),
			WithTracingCollector(tracingtest.NewCollector()),
		),
		WithConfig("Component", &c),
	)

	require.NoError(t, err)
	assert.Equal(t, componentConfig{Enabled: true, Level: 2}, seenAt)
}

func TestConfigValidation(t *testing.T) {
	var c componentConfig

	for _, tt := range []struct {
		name     string
		haveOpts []Option
		wantErr  string
	}{
		{
			name:     "unexported name",
			haveOpts: []Option{WithConfig("component", &c)},
			wantErr:  `fx: invalid config name "component", it must be an exported identifier`,
		},
		{
			name:     "reserved name",
			haveOpts: []Option{WithConfig("App", &c)},
			wantErr:  `fx: config "App" registered twice`,
		},
		{
			name: "duplicate name",
			haveOpts: []Option{
				WithConfig("Component", &c),
				WithConfig("Component", &componentConfig{}),
			},
			wantErr: `fx: config "Component" registered twice`,
		},
		{
			name:     "not a pointer",
			haveOpts: []Option{WithConfig("Component", c)},
			wantErr:  `fx: config "Component" must be a non nil pointer to a struct, got fx.componentConfig`,
		},
		{
			name: "provider without configuration",
			haveOpts: []Option{
				WithConfigOf(
					Provide(func(context.Context, *App) (int, error) { return 0, nil }),
				),
			},
			wantErr: errNoProviderConfig.Error(),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(tt.haveOpts...)

			require.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestConfigStruct(t *testing.T) {
	type appConfig struct {
		Queue string `default:"q" env:"FX_TEST_QUEUE"`
	}

	c := componentConfig{Level: 2}

	v, err := ConfigStruct[appConfig](WithConfig("Component", &c), WithControlAddr(":7070"))

	require.NoError(t, err)

	rv := reflect.ValueOf(v).Elem()

	assert.Equal(
		t,
		[]string{"FX", "App", "Component"},
		[]string{rv.Type().Field(0).Name, rv.Type().Field(1).Name, rv.Type().Field(2).Name},
	)
	assert.Equal(t, ":7070", rv.Field(0).Interface().(*settings).ControlAddr)
	assert.Equal(t, &appConfig{}, rv.Field(1).Interface())
	assert.Same(t, &c, rv.Field(2).Interface())

	_, err = ConfigStruct[appConfig](WithConfig("bad", &c))

	require.Error(t, err)
}

const fromTag = "from-tag"

type externalConfig struct {
	Port  int               `env:"FX_TEST_EXT_PORT"`
	Peers map[string]string `env:"FX_TEST_EXT_PEERS"`
}

type defaultedConfig struct {
	externalConfig

	Name string `default:"from-tag" env:"FX_TEST_EXT_NAME"`
}

func TestWithConfigDefault(t *testing.T) {
	dflt := defaultedConfig{
		externalConfig: externalConfig{Port: 8081, Peers: map[string]string{"a": "1"}},
		Name:           "from-value",
	}

	for _, tt := range []struct {
		name string

		haveEnv     map[string]string
		haveDefault any

		wantErr    string
		wantConfig defaultedConfig
	}{
		{
			name:       "no default",
			wantConfig: defaultedConfig{Name: fromTag},
		},
		{
			name:        "default, the tag wins over the value",
			haveDefault: dflt,
			wantConfig: defaultedConfig{
				externalConfig: externalConfig{Port: 8081, Peers: map[string]string{"a": "1"}},
				Name:           fromTag,
			},
		},
		{
			name:        "the environment overrides the default",
			haveEnv:     map[string]string{"FX_TEST_EXT_PORT": "9000"},
			haveDefault: dflt,
			wantConfig: defaultedConfig{
				externalConfig: externalConfig{Port: 9000, Peers: map[string]string{"a": "1"}},
				Name:           fromTag,
			},
		},
		{
			name:        "pointer",
			haveDefault: &dflt,
			wantErr:     "fx: the config default is a *fx.defaultedConfig, the configuration is a fx.defaultedConfig",
		},
		{
			name:        "other type",
			haveDefault: externalConfig{},
			wantErr:     "fx: the config default is a fx.externalConfig, the configuration is a fx.defaultedConfig",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.haveEnv {
				t.Setenv(k, v)
			}

			var (
				got defaultedConfig
				ran bool
			)

			err := Exec(
				context.Background(),
				func(_ context.Context, _ *App, c defaultedConfig) error {
					ran = true
					got = c

					return nil
				},
				WithControlAddr(""),
				WithPushGatewayURL(""),
				WithConfigDefault(tt.haveDefault),
			)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.False(t, ran)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantConfig, got)
		})
	}
}
