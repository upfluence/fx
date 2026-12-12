package fx

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/tracing/tracingtest"
)

func TestProvide(t *testing.T) {
	var (
		ctx = context.Background()

		baseCalls, derivedCalls, failingCalls int

		base = Provide(
			func(context.Context, *App) (int, error) {
				baseCalls++

				return 21, nil
			},
		)

		derived = Provide(
			func(ctx context.Context, app *App) (int, error) {
				derivedCalls++

				v, err := base.Get(ctx, app)

				return v * 2, err
			},
		)

		failing = Provide(
			func(context.Context, *App) (*int, error) {
				failingCalls++

				return nil, errBoom
			},
		)
	)

	for _, app := range []*App{newTestApp(t), newTestApp(t)} {
		for range 2 {
			v, err := derived.Get(ctx, app)

			require.NoError(t, err)
			assert.Equal(t, 42, v)

			v, err = base.Get(ctx, app)

			require.NoError(t, err)
			assert.Equal(t, 21, v)

			p, err := failing.Get(ctx, app)

			require.ErrorIs(t, err, errBoom)
			assert.Nil(t, p)
		}
	}

	assert.Equal(t, []int{2, 2, 2}, []int{baseCalls, derivedCalls, failingCalls})
}

type retryConfig struct {
	Retries int    `env:"FX_TEST_RETRIES"`
	Token   string `env:"FX_TEST_PROVIDER_TOKEN" required:"true"`
}

func TestProvideConfig(t *testing.T) {
	for _, tt := range []struct {
		name string

		haveEnv      map[string]string
		haveRegister bool

		wantErr    string
		wantSetup  bool
		wantConfig retryConfig
	}{
		{
			name:         "registered, read by Exec",
			haveEnv:      map[string]string{"FX_TEST_RETRIES": "5", "FX_TEST_PROVIDER_TOKEN": "x"},
			haveRegister: true,
			wantSetup:    true,
			wantConfig:   retryConfig{Retries: 5, Token: "x"},
		},
		{
			name:         "registered, a missing required field fails before the setup",
			haveRegister: true,
			wantErr:      "cant read the configuration",
		},
		{
			name:       "not registered, read when built",
			haveEnv:    map[string]string{"FX_TEST_PROVIDER_TOKEN": "x"},
			wantSetup:  true,
			wantConfig: retryConfig{Retries: 3, Token: "x"},
		},
		{
			name:      "not registered, a missing required field fails when built",
			wantSetup: true,
			wantErr:   "cant read the Retry configuration",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.haveEnv {
				t.Setenv(k, v)
			}

			var (
				setupRan  bool
				gotConfig retryConfig

				p = ProvideConfig(
					"Retry",
					retryConfig{Retries: 3},
					func(_ context.Context, _ *App, c retryConfig) (retryConfig, error) {
						return c, nil
					},
				)

				opts = []Option{
					WithControlAddr(""),
					WithPushGatewayURL(""),
					WithTracingCollector(tracingtest.NewCollector()),
				}
			)

			if tt.haveRegister {
				opts = append(opts, WithConfigOf(p))
			}

			err := Exec(
				context.Background(),
				func(ctx context.Context, app *App, _ NoConfig) error {
					setupRan = true

					var err error

					gotConfig, err = p.Get(ctx, app)

					return err
				},
				opts...,
			)

			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}

			assert.Equal(t, tt.wantSetup, setupRan)
			assert.Equal(t, tt.wantConfig, gotConfig)
		})
	}
}

func TestProvideConfigNewKeepsTheDefaults(t *testing.T) {
	t.Setenv("FX_TEST_RETRIES", "5")

	var (
		p = ProvideConfig(
			"Retry",
			retryConfig{Retries: 3, Token: "default"},
			func(_ context.Context, _ *App, c retryConfig) (retryConfig, error) {
				return c, nil
			},
		)

		app = newTestApp(t, WithConfigOf(p, p))
	)

	c, err := p.Get(context.Background(), app)

	require.NoError(t, err)
	assert.Equal(t, retryConfig{Retries: 3, Token: "default"}, c)
}

func TestSupply(t *testing.T) {
	var (
		ctx = context.Background()

		baseCalls int

		base = Provide(
			func(context.Context, *App) (int, error) {
				baseCalls++

				return 21, nil
			},
		)

		derived = Provide(
			func(ctx context.Context, app *App) (int, error) {
				v, err := base.Get(ctx, app)

				return v * 2, err
			},
		)

		supplied = newTestApp(t, Supply(base, 5))
		built    = newTestApp(t)
	)

	for _, tt := range []struct {
		name    string
		haveApp *App
		want    int
	}{
		{name: "supplied", haveApp: supplied, want: 10},
		{name: "built", haveApp: built, want: 42},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, err := derived.Get(ctx, tt.haveApp)

			require.NoError(t, err)
			assert.Equal(t, tt.want, v)
		})
	}

	assert.Equal(t, 1, baseCalls)
}
