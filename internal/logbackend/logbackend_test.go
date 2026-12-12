package logbackend

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/upfluence/log"
	"github.com/upfluence/log/record"
)

const (
	planID = "plan_id"
	rootID = "root_id"
)

type fakeExtractor string

func (fakeExtractor) Extract(context.Context, record.Level) []record.Field {
	return nil
}

type fakeBackend struct {
	tags       []string
	extractors []log.ContextExtractor
}

func (b *fakeBackend) WhitelistTag(fn func(string) bool) {
	for _, t := range []string{planID, rootID, "user_id"} {
		if fn(t) {
			b.tags = append(b.tags, t)
		}
	}
}

func (b *fakeBackend) RegisterContextExtractor(ce log.ContextExtractor) {
	b.extractors = append(b.extractors, ce)
}

func TestRegistry(t *testing.T) {
	var (
		r     Registry
		early fakeBackend
		late  fakeBackend

		want = fakeBackend{
			tags: []string{planID, rootID},
			extractors: []log.ContextExtractor{
				fakeExtractor("tracing"),
				fakeExtractor("app"),
				fakeExtractor("app"),
			},
		}
	)

	r.Register(&early)

	r.RegisterContextExtractorOnce("tracing", fakeExtractor("tracing"))
	r.RegisterContextExtractorOnce("tracing", fakeExtractor("ignored"))
	r.WhitelistTag(func(t string) bool { return t == planID })
	r.RegisterContextExtractor(fakeExtractor("app"))
	r.RegisterContextExtractor(fakeExtractor("app"))

	r.Register(&late)

	r.WhitelistTag(func(t string) bool { return t == rootID })

	assert.Equal(t, want, early)
	assert.Equal(t, want, late)
}
