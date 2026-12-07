package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
	"github.com/superfly/fly-go/flaps"
	"github.com/superfly/flyctl/internal/config"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/mock"
	"github.com/superfly/flyctl/internal/uiex"
	"github.com/superfly/flyctl/internal/uiexutil"
	"github.com/superfly/flyctl/iostreams"
)

// listContext is a context for runList against a Machines API that
// answers ListApps with body.
func listContext(t *testing.T, body string, jsonOutput bool) (context.Context, func() string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/apps", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("FLY_FLAPS_BASE_URL", srv.URL)
	io, _, out, _ := iostreams.Test()
	ctx := iostreams.NewContext(context.Background(), io)
	ctx = config.NewContext(ctx, &config.Config{JSONOutput: jsonOutput})
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.Bool("quiet", false, "")
	flags.String("org", "", "")
	ctx = flag.NewContext(ctx, flags)
	ctx = uiexutil.NewContextWithClient(ctx, &mock.UiexClient{
		ListOrganizationsFunc: func(ctx context.Context, admin bool) ([]uiex.Organization, error) {
			return []uiex.Organization{{Slug: "test-org", RawSlug: "test-org"}}, nil
		},
		GetAllAppsCurrentReleaseTimestampsFunc: func(ctx context.Context, orgSlug string) (*map[string]time.Time, error) {
			return &map[string]time.Time{}, nil
		},
	})
	client, err := flaps.NewWithOptions(ctx, flaps.NewClientOpts{})
	require.NoError(t, err)
	ctx = flapsutil.NewContextWithClient(ctx, client)
	return ctx, out.String
}

const holosApps = `{"apps":[
	{"name":"onyx-layer","status":"deployed","organization":{"slug":"test-org"},"holos":{"kind":"layer"}},
	{"name":"onyx-layer-store","status":"deployed","organization":{"slug":"test-org"},"holos":{"kind":"store","root":"onyx-layer"}},
	{"name":"pr-12","status":"deployed","organization":{"slug":"test-org"},"holos":{"kind":"preview","root":"onyx-layer"}}
],"next_cursor":null}`

func TestRunListShowsKindsAndRoots(t *testing.T) {
	ctx, out := listContext(t, holosApps, false)
	require.NoError(t, runList(ctx))
	require.Regexp(t, `NAME[\s│]+OWNER[\s│]+STATUS[\s│]+KIND[\s│]+ROOT[\s│]+LATEST DEPLOY`, out())
	require.Regexp(t, `onyx-layer[\s│]+test-org[\s│]+deployed[\s│]+layer[ │]+\n`, out())
	require.Regexp(t, `onyx-layer-store[\s│]+test-org[\s│]+deployed[\s│]+store[\s│]+onyx-layer`, out())
	require.Regexp(t, `pr-12[\s│]+test-org[\s│]+deployed[\s│]+preview[\s│]+onyx-layer`, out())
}

func TestRunListJSONShowsKindsAndRoots(t *testing.T) {
	ctx, out := listContext(t, holosApps, true)
	require.NoError(t, runList(ctx))
	require.Contains(t, out(), `"Kind": "preview"`)
	require.Contains(t, out(), `"Root": "onyx-layer"`)
}

// TestRunListWithoutHolos: an answer with no holos object, as Fly.io's,
// shows no Kind or Root column and no such JSON key.
func TestRunListWithoutHolos(t *testing.T) {
	const stock = `{"apps":[{"name":"web","status":"deployed","organization":{"slug":"test-org"}}],"next_cursor":null}`
	ctx, out := listContext(t, stock, false)
	require.NoError(t, runList(ctx))
	require.NotContains(t, out(), "KIND")
	require.NotContains(t, out(), "ROOT")

	ctx, out = listContext(t, stock, true)
	require.NoError(t, runList(ctx))
	require.NotContains(t, out(), "Kind")
	require.NotContains(t, out(), `"Root"`)
}
