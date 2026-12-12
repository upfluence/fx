// Package pkgv1 forwards the error tags and the context extractors
// registered by fx to the error logger and the logger of pkg v1, for the
// applications still logging with it. Import it for its side effects:
//
//	import _ "github.com/upfluence/fx/compat/pkgv1"
package pkgv1

import (
	"github.com/upfluence/fx/internal/logbackend"
	"github.com/upfluence/log"
	"github.com/upfluence/pkg/error_logger"
	pkglog "github.com/upfluence/pkg/log"
)

func init() {
	logbackend.Register(backend{})
}

type backend struct{}

func (backend) WhitelistTag(fn func(string) bool) {
	error_logger.DefaultErrorLogger.WhitelistTag(fn)
}

func (backend) RegisterContextExtractor(ce log.ContextExtractor) {
	pkglog.RegisterContextExtractor(ce)
}
