package pkgv1

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/upfluence/fx/internal/logbackend"
	"github.com/upfluence/log/record"
	pkglog "github.com/upfluence/pkg/log"
)

type noopExtractor struct{}

func (noopExtractor) Extract(context.Context, record.Level) []record.Field {
	return nil
}

func TestInitRegistersTheBackend(t *testing.T) {
	before := pkglog.Logger

	logbackend.RegisterContextExtractor(noopExtractor{})

	assert.NotSame(t, before, pkglog.Logger)
}
