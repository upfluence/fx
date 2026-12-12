package fxtest

import (
	"context"
	"maps"
	"strings"

	"github.com/upfluence/cfg"
	dflt "github.com/upfluence/cfg/provider/default"

	"github.com/upfluence/fx"
)

// Env reads the configuration of the App from vs only, a map of environment
// variables, and from the default struct tags: never from the environment
// of the process nor from its flags, so that the tests do not depend on the
// machine running them and can run in parallel.
func Env(vs map[string]string) fx.Option {
	return fx.WithConfigurator(
		cfg.NewConfiguratorWithOptions(
			cfg.HonorRequired,
			cfg.WithProviders(dflt.Provider{}, envProvider(maps.Clone(vs))),
		),
	)
}

// envProvider is the environment provider of cfg, reading a map.
type envProvider map[string]string

func (envProvider) StructTag() string { return "env" }

func (envProvider) DefaultFieldValue(name string) string { return strings.ToUpper(name) }

func (envProvider) JoinFieldKeys(prefix, key string) string { return prefix + "_" + key }

func (p envProvider) Provide(_ context.Context, k string) (string, bool, error) {
	v, ok := p[k]

	return v, ok, nil
}

func (p envProvider) SubKeys(_ context.Context, prefix string) ([]string, error) {
	var (
		keys []string
		seen = make(map[string]struct{})
	)

	for k := range p {
		rest, ok := strings.CutPrefix(k, prefix+"_")

		if !ok {
			continue
		}

		rest, _, _ = strings.Cut(rest, "_")

		if _, ok := seen[rest]; ok || rest == "" {
			continue
		}

		seen[rest] = struct{}{}
		keys = append(keys, rest)
	}

	return keys, nil
}
