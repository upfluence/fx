package fx

import (
	"path"
	"regexp"
	"runtime/debug"
)

const projectNameEnv = "PROJECT_NAME"

var majorVersionSuffix = regexp.MustCompile(`^v[0-9]+$`)

// defaultProjectName returns the PROJECT_NAME environment variable or, when
// it is not set, the last element of the path of the main module. It
// returns an empty string when neither is known.
func defaultProjectName(lookupEnv func(string) (string, bool), readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if v, ok := lookupEnv(projectNameEnv); ok && v != "" {
		return v
	}

	bi, ok := readBuildInfo()

	if !ok {
		return ""
	}

	return projectFromModulePath(bi.Main.Path)
}

// projectFromModulePath returns the last element of a module path, ignoring
// its major version suffix: order-api for github.com/acme/order-api and
// github.com/acme/order-api/v2.
func projectFromModulePath(p string) string {
	if p == "" || p == "command-line-arguments" {
		return ""
	}

	if base := path.Base(p); majorVersionSuffix.MatchString(base) && path.Dir(p) != "." {
		p = path.Dir(p)
	}

	return path.Base(p)
}
