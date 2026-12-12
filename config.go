package fx

import (
	"context"
	"reflect"
	"regexp"

	"github.com/upfluence/errors"
)

var (
	configNamePattern = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*$`)

	errNoProviderConfig = errors.New(
		"fx: the provider has no configuration, declare it with ProvideConfig",
	)
)

type namedConfig struct {
	name string
	v    any
}

// Options groups options into one, e.g. for a component made of several.
func Options(opts ...Option) Option {
	return func(o *options) {
		for _, opt := range opts {
			opt(o)
		}
	}
}

// WithConfig registers v, a non nil pointer to a struct, to be read by Exec
// with the configuration of the application, in the same call: its fields
// are listed by the -h flag under name, and a missing required field fails
// before the App is built. The value v points to gives the defaults.
//
// It is meant for the components acting before the setup function, e.g. an
// option building the tracing collector: they read v once the App is built.
// The providers declare their configuration with ProvideConfig instead.
//
// name must be an exported identifier, unique among the registered
// configurations, FX and App being reserved. New does not read the
// configuration: v keeps its defaults.
func WithConfig(name string, v any) Option {
	return func(o *options) {
		o.configs = append(o.configs, namedConfig{name: name, v: v})
	}
}

// WithConfigDefault sets the value the configuration of the application
// starts from, e.g. when its defaults are built by a function of another
// package:
//
//	fx.WithConfigDefault(config{Pool: pool.DefaultConfig()})
//
// The default tags, the environment and the flags then apply over it: a
// tag on a field set by v wins, set a field one way only. v must be of the
// type T of the setup function, not a pointer to it: Exec and ConfigStruct
// fail otherwise, before anything is built. It is copied shallowly.
func WithConfigDefault(v any) Option {
	return func(o *options) { o.configDefault = v }
}

// WithConfigOf reads the configuration of providers declared with
// ProvideConfig with the configuration of the application, see WithConfig.
// The configuration of a provider not registered is read when it is built,
// and is not listed by the -h flag.
func WithConfigOf(ps ...Configurable) Option {
	return func(o *options) {
		for _, p := range ps {
			pc := p.configuration()

			if pc == nil {
				o.errs = append(o.errs, errNoProviderConfig)

				continue
			}

			if _, ok := o.providerConfigs[pc]; ok {
				continue
			}

			if o.providerConfigs == nil {
				o.providerConfigs = make(map[*providerConfig]any)
			}

			v := pc.newValue()

			o.providerConfigs[pc] = v
			o.configs = append(o.configs, namedConfig{name: pc.name, v: v})
		}
	}
}

func (o *options) validate() error {
	if len(o.errs) > 0 {
		return errors.Combine(o.errs...)
	}

	seen := map[string]struct{}{"FX": {}, "App": {}}

	for _, c := range o.configs {
		if !configNamePattern.MatchString(c.name) {
			return errors.Newf(
				"fx: invalid config name %q, it must be an exported identifier",
				c.name,
			)
		}

		if _, ok := seen[c.name]; ok {
			return errors.Newf("fx: config %q registered twice", c.name)
		}

		seen[c.name] = struct{}{}

		if !isStructPointer(c.v) {
			return errors.Newf(
				"fx: config %q must be a non nil pointer to a struct, got %T",
				c.name,
				c.v,
			)
		}
	}

	return nil
}

func isStructPointer(v any) bool {
	rv := reflect.ValueOf(v)

	return rv.Kind() == reflect.Pointer &&
		!rv.IsNil() &&
		rv.Elem().Kind() == reflect.Struct
}

// populate reads the settings of the App, the configuration of the
// application and the registered configurations with a single configurator
// call, so that the help lists all of them. They are gathered as the
// pointer fields of a struct built at run time.
func (o *options) populate(ctx context.Context, app any) error {
	return errors.Wrap(
		o.configurator.Populate(ctx, o.configStruct(app)),
		"cant read the configuration",
	)
}

// ConfigStruct returns the struct read by Exec for a configuration T, with
// its defaults: the settings of the App, T and the configurations
// registered by the options. It describes the configuration, e.g. to write
// the help of a command.
func ConfigStruct[T any](opts ...Option) (any, error) {
	o := newOptions(opts)

	if err := o.validate(); err != nil {
		return nil, err
	}

	c, err := initialConfig[T](&o)

	if err != nil {
		return nil, err
	}

	return o.configStruct(&c), nil
}

// initialConfig returns the value the configuration T starts from: the one
// given to WithConfigDefault, or the zero value.
func initialConfig[T any](o *options) (T, error) {
	var c T

	if o.configDefault == nil {
		return c, nil
	}

	c, ok := o.configDefault.(T)

	if !ok {
		return c, errors.Newf(
			"fx: the config default is a %T, the configuration is a %v",
			o.configDefault,
			reflect.TypeFor[T](),
		)
	}

	return c, nil
}

// configStruct gathers the configurations as the pointer fields of a struct
// built at run time.
func (o *options) configStruct(app any) any {
	cs := append(
		[]namedConfig{{name: "FX", v: &o.settings}, {name: "App", v: app}},
		o.configs...,
	)

	fields := make([]reflect.StructField, len(cs))

	for i, c := range cs {
		fields[i] = reflect.StructField{
			Name: c.name,
			Type: reflect.TypeOf(c.v),
			Tag:  `env:"" flag:""`,
		}
	}

	root := reflect.New(reflect.StructOf(fields))

	for i, c := range cs {
		root.Elem().Field(i).Set(reflect.ValueOf(c.v))
	}

	return root.Interface()
}
