package fx

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/log"
	"github.com/upfluence/log/record"
	pkglog "github.com/upfluence/pkg/v2/log"

	"github.com/upfluence/fx/internal/logbackend"
)

type appExtractor struct{}

func (appExtractor) Extract(context.Context, record.Level) []record.Field {
	return nil
}

type recordingBackend struct {
	mu         sync.Mutex
	tagFns     []func(string) bool
	extractors []log.ContextExtractor
}

func (b *recordingBackend) WhitelistTag(fn func(string) bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.tagFns = append(b.tagFns, fn)
}

func (b *recordingBackend) RegisterContextExtractor(ce log.ContextExtractor) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.extractors = append(b.extractors, ce)
}

func TestAppLogging(t *testing.T) {
	var (
		b    recordingBackend
		app  = newTestApp(t)
		tags = []string{"plan_id", "root_id"}
	)

	app.WhitelistErrorTags(tags...)

	tags[0] = "mutated"

	logbackend.Register(&b)

	app.RegisterContextExtractor(appExtractor{})

	require.NotEmpty(t, b.tagFns)

	fn := b.tagFns[len(b.tagFns)-1]

	assert.Equal(
		t,
		[]bool{true, true, false, false},
		[]bool{fn("plan_id"), fn("root_id"), fn("mutated"), fn("user_id")},
	)
	assert.Contains(t, b.extractors, log.ContextExtractor(appExtractor{}))
}

func TestAppLogger(t *testing.T) {
	l := log.NewLogger()

	assert.Same(t, l, newTestApp(t, WithLogger(l)).Logger())
	assert.Same(t, pkglog.Logger, newTestApp(t).Logger())
}
