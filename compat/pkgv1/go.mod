module github.com/upfluence/fx/compat/pkgv1

go 1.24.0

// fx is not released yet: build against the fx of the repository until it
// is.
replace github.com/upfluence/fx => ../..

require (
	github.com/stretchr/testify v1.12.1
	github.com/upfluence/fx v0.0.0-00010101000000-000000000000
	github.com/upfluence/log v0.0.10
	github.com/upfluence/pkg v1.14.0
)

require (
	github.com/getsentry/sentry-go v0.45.0 // indirect
	github.com/upfluence/errors v0.2.20 // indirect
	github.com/upfluence/pkg/v2 v2.2.2 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/sys v0.41.0 // indirect
	golang.org/x/text v0.34.0 // indirect
)
