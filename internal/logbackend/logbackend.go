// Package logbackend forwards the error tags and the context extractors
// registered by fx to the process-wide error loggers and loggers. The pkg v2
// ones are registered by default, the compat packages add the others.
package logbackend

import (
	"sync"

	"github.com/upfluence/log"
	"github.com/upfluence/pkg/v2/error_logger"
	pkglog "github.com/upfluence/pkg/v2/log"
)

// Backend is a process-wide error logger and logger.
type Backend interface {
	WhitelistTag(func(string) bool)
	RegisterContextExtractor(log.ContextExtractor)
}

type pkgV2Backend struct{}

func (pkgV2Backend) WhitelistTag(fn func(string) bool) {
	error_logger.DefaultErrorLogger.WhitelistTag(fn)
}

func (pkgV2Backend) RegisterContextExtractor(ce log.ContextExtractor) {
	pkglog.RegisterContextExtractor(ce)
}

// Registry forwards the calls to its backends. The calls are recorded and
// replayed to the backends registered later, so the order of the
// registrations does not matter.
type Registry struct {
	mu       sync.Mutex
	backends []Backend
	calls    []func(Backend)
	keys     map[string]struct{}
}

func (r *Registry) do(fn func(Backend)) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, fn)

	for _, b := range r.backends {
		fn(b)
	}
}

// Register adds a backend and replays the calls made so far.
func (r *Registry) Register(b Backend) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.backends = append(r.backends, b)

	for _, fn := range r.calls {
		fn(b)
	}
}

// WhitelistTag whitelists the error tags accepted by fn.
func (r *Registry) WhitelistTag(fn func(string) bool) {
	r.do(func(b Backend) { b.WhitelistTag(fn) })
}

// RegisterContextExtractor adds ce to the loggers.
func (r *Registry) RegisterContextExtractor(ce log.ContextExtractor) {
	r.do(func(b Backend) { b.RegisterContextExtractor(ce) })
}

// RegisterContextExtractorOnce adds ce to the loggers unless an extractor
// was already registered with the same key: the loggers keep every
// extractor, building several Apps must not grow their chain.
func (r *Registry) RegisterContextExtractorOnce(key string, ce log.ContextExtractor) {
	r.mu.Lock()

	if _, ok := r.keys[key]; ok {
		r.mu.Unlock()

		return
	}

	if r.keys == nil {
		r.keys = make(map[string]struct{})
	}

	r.keys[key] = struct{}{}
	r.mu.Unlock()

	r.RegisterContextExtractor(ce)
}

// Default is the registry of the process, forwarding to pkg v2 by default.
var Default = &Registry{backends: []Backend{pkgV2Backend{}}}

// Register adds a backend to Default.
func Register(b Backend) { Default.Register(b) }

// WhitelistTag calls Default.WhitelistTag.
func WhitelistTag(fn func(string) bool) { Default.WhitelistTag(fn) }

// RegisterContextExtractor calls Default.RegisterContextExtractor.
func RegisterContextExtractor(ce log.ContextExtractor) {
	Default.RegisterContextExtractor(ce)
}

// RegisterContextExtractorOnce calls Default.RegisterContextExtractorOnce.
func RegisterContextExtractorOnce(key string, ce log.ContextExtractor) {
	Default.RegisterContextExtractorOnce(key, ce)
}
