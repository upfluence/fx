package fx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/pkg/v2/peer"
)

const (
	orderModulePath = "github.com/acme/order-api"
	orderProject    = "order-api"
)

func TestDefaultProjectName(t *testing.T) {
	for _, tt := range []struct {
		name string

		haveEnv        map[string]string
		haveModulePath string
		haveBuildInfo  bool

		want string
	}{
		{
			name:           "the environment wins",
			haveEnv:        map[string]string{projectNameEnv: "from-env"},
			haveModulePath: orderModulePath,
			haveBuildInfo:  true,
			want:           "from-env",
		},
		{
			name:           "an empty environment variable is ignored",
			haveEnv:        map[string]string{projectNameEnv: ""},
			haveModulePath: orderModulePath,
			haveBuildInfo:  true,
			want:           orderProject,
		},
		{
			name:           "module path",
			haveModulePath: orderModulePath,
			haveBuildInfo:  true,
			want:           orderProject,
		},
		{
			name:           "major version suffix",
			haveModulePath: "github.com/acme/order-api/v2",
			haveBuildInfo:  true,
			want:           orderProject,
		},
		{
			name:           "single element module path",
			haveModulePath: "v2",
			haveBuildInfo:  true,
			want:           "v2",
		},
		{
			name:           "go run of a file",
			haveModulePath: "command-line-arguments",
			haveBuildInfo:  true,
		},
		{
			name: "no build info",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := defaultProjectName(
				func(k string) (string, bool) {
					v, ok := tt.haveEnv[k]

					return v, ok
				},
				func() (*debug.BuildInfo, bool) {
					return &debug.BuildInfo{Main: debug.Module{Path: tt.haveModulePath}}, tt.haveBuildInfo
				},
			)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestProjectNameOption(t *testing.T) {
	pe := &peer.Peer{AppName: "api", ProjectName: "from-peer"}

	for _, tt := range []struct {
		name     string
		haveOpts []Option
		want     string
	}{
		{
			name:     "the project of the peer is kept",
			haveOpts: []Option{WithPeer(pe)},
			want:     "from-peer",
		},
		{
			name:     "the option overrides the peer",
			haveOpts: []Option{WithPeer(pe), WithProjectName("from-option")},
			want:     "from-option",
		},
		{
			name:     "the option overrides the environment",
			haveOpts: []Option{WithProjectName("from-option")},
			want:     "from-option",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(projectNameEnv, "from-env")

			o := newOptions(tt.haveOpts)

			assert.Equal(t, tt.want, o.peer.ProjectName)
			assert.Equal(t, "from-peer", pe.ProjectName)
		})
	}
}

func TestScopeIsPrefixedWithTheProject(t *testing.T) {
	app := newTestApp(t, WithProjectName("fx-scope-test"))

	app.Scope().Counter("calls").Inc()

	h := app.ControlHandler()

	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	body, err := io.ReadAll(rec.Result().Body)

	require.NoError(t, err)
	assert.Contains(t, string(body), "fx_scope_test_calls")
}
