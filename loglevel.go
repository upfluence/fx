package fx

import (
	"maps"
	"strings"

	"github.com/upfluence/errors"
	"github.com/upfluence/log/record"
)

// LogComponent is the component of the records of the lifecycle of the App,
// e.g. a component starting.
const LogComponent = "fx"

var logLevels = map[string]record.Level{
	"debug":   record.Debug,
	"info":    record.Info,
	"notice":  record.Notice,
	"warning": record.Warning,
	"error":   record.Error,
}

// LogLevel is a record.Level read from the configuration by its name, e.g.
// info.
type LogLevel record.Level

// Parse implements the parsing of the configuration.
func (l *LogLevel) Parse(v string) error {
	lvl, ok := logLevels[strings.ToLower(strings.TrimSpace(v))]

	if !ok {
		return errors.Newf("fx: unknown log level %q", v)
	}

	*l = LogLevel(lvl)

	return nil
}

// WithDefaultLogLevel sets the level the components log their routine
// records at, e.g. a successful call. It is not the threshold of the logger,
// LOGGER_LEVEL, and the errors keep their own level. Default is
// record.Notice.
func WithDefaultLogLevel(lvl record.Level) Option {
	return func(o *options) { o.defaultLogLevel = lvl }
}

// WithComponentLogLevel sets the level the component name, and its sub
// components, log their routine records at. Names are dot separated: the
// level of thrift applies to thrift.client unless it has its own. The
// LOG_LEVELS setting overrides it.
func WithComponentLogLevel(name string, lvl record.Level) Option {
	return func(o *options) {
		o.componentLogLevels = maps.Clone(o.componentLogLevels)

		if o.componentLogLevels == nil {
			o.componentLogLevels = make(map[string]record.Level)
		}

		o.componentLogLevels[name] = lvl
	}
}

// ComponentLogLevel returns the level the component name logs its routine
// records at, see WithComponentLogLevel and WithDefaultLogLevel.
func (a *App) ComponentLogLevel(name string) record.Level {
	if lvl, ok := a.LookupComponentLogLevel(name); ok {
		return lvl
	}

	return a.opts.defaultLogLevel
}

// LookupComponentLogLevel returns the level set for the component name or
// one of its parents, and whether one is set. It lets a component pick its
// own default when none is set.
func (a *App) LookupComponentLogLevel(name string) (record.Level, bool) {
	for {
		if lvl, ok := a.logLevels[name]; ok {
			return lvl, true
		}

		i := strings.LastIndexByte(name, '.')

		if i < 0 {
			return 0, false
		}

		name = name[:i]
	}
}

func (o *options) componentLevels() map[string]record.Level {
	lvls := maps.Clone(o.componentLogLevels)

	if lvls == nil {
		lvls = make(map[string]record.Level, len(o.LogLevels))
	}

	for name, lvl := range o.LogLevels {
		lvls[strings.TrimSpace(name)] = record.Level(lvl)
	}

	return lvls
}
