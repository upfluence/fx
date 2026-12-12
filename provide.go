package fx

import (
	"context"
	"maps"
	"sync"

	"github.com/upfluence/errors"
)

// Provider is a dependency of the applications, built once per App.
//
// Declare the dependencies shared by the programs of a project once, in a
// package of the project, and get them from the setup functions:
//
//	var DB = fx.Provide(
//		func(ctx context.Context, app *fx.App) (*sql.DB, error) {
//			db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
//
//			if err != nil {
//				return nil, errors.Wrap(err, "cant open the db")
//			}
//
//			app.OnStopClose(db)
//
//			return db, nil
//		},
//	)
//
//	db, err := DB.Get(ctx, app)
type Provider[T any] struct {
	fn  func(context.Context, *App) (T, error)
	cfg *providerConfig
}

// Configurable is a provider, given to WithConfigOf. Only the providers
// declared with ProvideConfig have a configuration.
type Configurable interface {
	configuration() *providerConfig
}

type providerConfig struct {
	name string

	// newValue returns a pointer to a copy of the defaults.
	newValue func() any
}

func (p *Provider[T]) configuration() *providerConfig { return p.cfg }

// Provide declares a dependency built by fn. fn can get other dependencies,
// but must not depend on itself.
func Provide[T any](fn func(context.Context, *App) (T, error)) *Provider[T] {
	return &Provider[T]{fn: fn}
}

// ProvideConfig declares a dependency built by fn from its configuration C,
// a struct read from the same sources as the configuration of the
// application, starting from defaults:
//
//	var TypedClient = fx.ProvideConfig(
//		"ESClient",
//		ClientConfig{},
//		func(ctx context.Context, app *fx.App, c ClientConfig) (*elasticsearch.TypedClient, error) {
//			return NewTypedClient(ctx, app.Peer().ProjectName, app.Peer().Environment, c)
//		},
//	)
//
// Register the provider with WithConfigOf for its configuration to be read
// with the configuration of the application, listed by the -h flag under
// name. Otherwise it is read when the dependency is built. The defaults are
// copied shallowly.
func ProvideConfig[C, T any](name string, defaults C, fn func(context.Context, *App, C) (T, error)) *Provider[T] {
	pc := providerConfig{
		name: name,
		newValue: func() any {
			c := defaults

			return &c
		},
	}

	return &Provider[T]{
		cfg: &pc,
		fn: func(ctx context.Context, app *App) (T, error) {
			var zero T

			v, err := app.providerConfig(ctx, &pc)

			if err != nil {
				return zero, err
			}

			c, ok := v.(*C)

			if !ok {
				return zero, errors.Newf("fx: unexpected %T config for %q", v, name)
			}

			return fn(ctx, app, *c)
		},
	}
}

// providerConfig returns the configuration of a provider: read by Exec
// when the provider was registered with WithConfigOf, read now otherwise.
func (a *App) providerConfig(ctx context.Context, pc *providerConfig) (any, error) {
	if v, ok := a.opts.providerConfigs[pc]; ok {
		return v, nil
	}

	v := pc.newValue()

	if err := a.opts.configurator.Populate(ctx, v); err != nil {
		return nil, errors.Wrapf(err, "cant read the %s configuration", pc.name)
	}

	return v, nil
}

// Supply makes p return v for the App instead of building it, e.g. to give
// a fake to the dependencies built on p, or a resource built before the App.
// The function of p is not called, and v is not released when the App
// stops.
func Supply[T any](p *Provider[T], v T) Option {
	return func(o *options) {
		o.supplied = maps.Clone(o.supplied)

		if o.supplied == nil {
			o.supplied = make(map[any]any)
		}

		o.supplied[p] = v
	}
}

func suppliedValues(supplied map[any]any) map[any]*value {
	vs := make(map[any]*value, len(supplied))

	for p, v := range supplied {
		val := &value{v: v}

		val.once.Do(func() {})
		vs[p] = val
	}

	return vs
}

type value struct {
	once sync.Once
	v    any
	err  error
}

// Get returns the dependency of app, building it on the first call. The
// error of the build is returned by every call.
func (p *Provider[T]) Get(ctx context.Context, app *App) (T, error) {
	app.mu.Lock()

	v, ok := app.values[p]

	if !ok {
		v = &value{}
		app.values[p] = v
	}

	app.mu.Unlock()

	v.once.Do(func() { v.v, v.err = p.fn(ctx, app) })

	if v.err != nil {
		var zero T

		return zero, v.err
	}

	t, _ := v.v.(T)

	return t, nil
}
