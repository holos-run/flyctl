package holos

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/superfly/fly-go/flaps"

	"github.com/superfly/flyctl/internal/appconfig"
	"github.com/superfly/flyctl/internal/config"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/mock"
	"github.com/superfly/flyctl/internal/uiex"
	"github.com/superfly/flyctl/internal/uiexutil"
	"github.com/superfly/flyctl/iostreams"
)

// platform is a Machines API with kinds, as machines-api answers it.
type platform struct {
	mu      sync.Mutex
	apps    map[string]bool
	creates []map[string]any
}

var testKinds = []Kind{
	{Name: "app", Description: "An app.", Default: true},
	{Name: "layer", Description: "A persistence layer.", Root: true},
	{Name: "preview", Description: "A preview.", Joins: []string{"layer"}},
}

func (p *platform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/kinds":
		_ = json.NewEncoder(w).Encode(map[string]any{"kinds": testKinds})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/kinds/preview":
		k := testKinds[2]
		k.Params = []Param{{Name: "pr", Type: "integer", Description: "The pull request.", Required: true}}
		k.Roots = []Root{{Name: "onyx-layer-3f9a", Kind: "layer"}}
		_ = json.NewEncoder(w).Encode(k)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/kinds/"):
		name := strings.TrimPrefix(r.URL.Path, "/v1/kinds/")
		for _, k := range testKinds {
			if k.Name == name {
				_ = json.NewEncoder(w).Encode(k)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "No kind " + name + " on this platform; run fly kinds list."})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/apps":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.creates = append(p.creates, body)
		p.apps[body["name"].(string)] = true
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(flaps.App{Name: body["name"].(string)})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/apps/"):
		name := strings.TrimPrefix(r.URL.Path, "/v1/apps/")
		if !p.apps[name] {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "not_found"})
			return
		}
		_ = json.NewEncoder(w).Encode(flaps.App{Name: name, Status: "pending"})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// testContext is a context whose flaps client calls p, with streams that
// are not a terminal.
func testContext(t *testing.T, p http.Handler) context.Context {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	t.Setenv("FLY_FLAPS_BASE_URL", srv.URL)
	ctx := context.Background()
	client, err := flaps.NewWithOptions(ctx, flaps.NewClientOpts{})
	require.NoError(t, err)
	ctx = flapsutil.NewContextWithClient(ctx, client)
	streams, _, _, _ := iostreams.Test()
	ctx = iostreams.NewContext(ctx, streams)
	ctx = config.NewContext(ctx, &config.Config{})
	ctx = uiexutil.NewContextWithClient(ctx, &mock.UiexClient{
		ListOrganizationsFunc: func(context.Context, bool) ([]uiex.Organization, error) {
			return []uiex.Organization{{Slug: "test-org", InternalNumericID: 7}}, nil
		},
	})
	cmd := &cobra.Command{}
	flag.Add(cmd, Flags(), flag.Yes())
	return flag.NewContext(ctx, cmd.Flags())
}

func TestCreateAppRequestJSON(t *testing.T) {
	stock := CreateAppRequest{CreateAppRequest: flaps.CreateAppRequest{Name: "a", Org: "o"}}
	b, err := json.Marshal(stock)
	require.NoError(t, err)
	want, _ := json.Marshal(flaps.CreateAppRequest{Name: "a", Org: "o"})
	assert.JSONEq(t, string(want), string(b), "with no holos object the body is flaps' own")

	withKind := CreateAppRequest{CreateAppRequest: flaps.CreateAppRequest{Name: "pr-12", Org: "o"},
		Holos: &Request{Kind: "preview", Root: "onyx-layer-3f9a", Params: map[string]string{"pr": "12"}}}
	b, err = json.Marshal(withKind)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	assert.Equal(t, "pr-12", got["name"])
	assert.Equal(t, map[string]any{"kind": "preview", "root": "onyx-layer-3f9a", "params": map[string]any{"pr": "12"}}, got["holos"])

	b, err = json.Marshal(CreateAppRequest{Holos: &Request{Kind: "app"}})
	require.NoError(t, err)
	assert.Contains(t, string(b), `"holos":{"kind":"app"}`, "unset fields are left out")
}

func TestCreateAppSendsHolos(t *testing.T) {
	p := &platform{apps: map[string]bool{}}
	ctx := testContext(t, p)
	client := flapsutil.ClientFromContext(ctx)

	app, err := CreateApp(ctx, client, flaps.CreateAppRequest{Name: "pr-12", Org: "test-org"}, &Request{Kind: "preview", Root: "onyx-layer-3f9a", Params: map[string]string{"pr": "12"}})
	require.NoError(t, err)
	assert.Equal(t, "pr-12", app.Name)
	_, err = CreateApp(ctx, client, flaps.CreateAppRequest{Name: "plain", Org: "test-org"}, nil)
	require.NoError(t, err)

	require.Len(t, p.creates, 2)
	assert.Equal(t, map[string]any{"kind": "preview", "root": "onyx-layer-3f9a", "params": map[string]any{"pr": "12"}}, p.creates[0]["holos"])
	_, has := p.creates[1]["holos"]
	assert.False(t, has, "a create with no kind sends no holos object")
}

func TestKindsCalls(t *testing.T) {
	ctx := testContext(t, &platform{apps: map[string]bool{}})
	client := flapsutil.ClientFromContext(ctx)
	kinds, err := ListKinds(ctx, client)
	require.NoError(t, err)
	assert.Equal(t, testKinds, kinds)

	k, err := ShowKind(ctx, client, "preview")
	require.NoError(t, err)
	assert.Equal(t, []Root{{Name: "onyx-layer-3f9a", Kind: "layer"}}, k.Roots)
	assert.True(t, k.Params[0].Required)

	_, err = ShowKind(ctx, client, "onyx-previw")
	assert.True(t, IsNotFound(err))
	assert.EqualError(t, err, "No kind onyx-previw on this platform; run fly kinds list.")
}

func TestParseParamsAndMerge(t *testing.T) {
	got, err := ParseParams([]string{"pr=12", "url=http://x/?a=b"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"pr": "12", "url": "http://x/?a=b"}, got)
	_, err = ParseParams([]string{"novalue"})
	assert.Error(t, err)
	_, err = ParseParams([]string{"a=1", "a=2"})
	assert.Error(t, err)

	base := &Request{Kind: "preview", Root: "r1", Params: map[string]string{"pr": "1", "tier": "small"}}
	assert.Equal(t, &Request{Kind: "preview", Root: "r2", Params: map[string]string{"pr": "2", "tier": "small"}},
		Merge(base, &Request{Root: "r2", Params: map[string]string{"pr": "2"}}))
	assert.Equal(t, &Request{Kind: "app"}, Merge(base, &Request{Kind: "app"}), "another kind drops the section's root and parameters")
	assert.Equal(t, base, Merge(base, nil))
	assert.Nil(t, Merge(nil, nil))
}

func TestFromFlags(t *testing.T) {
	cmd := &cobra.Command{}
	flag.Add(cmd, Flags())
	require.NoError(t, cmd.ParseFlags([]string{"--kind", "preview", "--param", "pr=12", "--param", "tier=large", "--root", "onyx-layer-3f9a"}))
	r, err := FromFlags(flag.NewContext(context.Background(), cmd.Flags()))
	require.NoError(t, err)
	assert.Equal(t, &Request{Kind: "preview", Root: "onyx-layer-3f9a", Params: map[string]string{"pr": "12", "tier": "large"}}, r)

	cmd = &cobra.Command{}
	flag.Add(cmd, Flags())
	r, err = FromFlags(flag.NewContext(context.Background(), cmd.Flags()))
	require.NoError(t, err)
	assert.Nil(t, r, "no flags, no holos object")
}

func TestChooseWithoutATerminal(t *testing.T) {
	ctx := testContext(t, &platform{apps: map[string]bool{}})

	// Nothing named: the default kind, with no prompt.
	r, err := Choose(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, &Request{Kind: "app"}, r)

	// A member kind's root and parameters go to the create as given, with
	// no prompt: the create refuses what is missing with machines-api's
	// own sentence.
	r, err = Choose(ctx, &Request{Kind: "preview"})
	require.NoError(t, err)
	assert.Equal(t, &Request{Kind: "preview"}, r)

	// Fly.io's API has no kinds: no holos object, unless one was asked for.
	ctx = testContext(t, http.NotFoundHandler())
	r, err = Choose(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, r)
	_, err = Choose(ctx, &Request{Kind: "preview"})
	assert.EqualError(t, err, "This platform has no kinds of app; drop --kind, --param and --root, and the [holos] section of fly.toml.")
}

func TestEnsureApp(t *testing.T) {
	p := &platform{apps: map[string]bool{"live": true}}
	ctx := testContext(t, p)
	streams, _, stdout, out := iostreams.Test()
	ctx = iostreams.NewContext(ctx, streams)

	cfg := appconfig.NewConfig()
	cfg.Holos = &appconfig.Holos{Kind: "preview", Root: "onyx-layer-3f9a", Params: map[string]string{"pr": "12"}}
	require.NoError(t, EnsureApp(ctx, cfg, "pr-12"))
	assert.Equal(t, "Creating app pr-12 of kind preview in set onyx-layer-3f9a\n", out.String())
	require.Len(t, p.creates, 1)
	assert.Equal(t, "test-org", p.creates[0]["org_slug"])
	assert.Equal(t, map[string]any{"kind": "preview", "root": "onyx-layer-3f9a", "params": map[string]any{"pr": "12"}}, p.creates[0]["holos"])

	// An app that exists, or a fly.toml with no [holos] kind: nothing.
	out.Reset()
	require.NoError(t, EnsureApp(ctx, cfg, "live"))
	require.NoError(t, EnsureApp(ctx, appconfig.NewConfig(), "other"))
	assert.Empty(t, out.String())
	assert.Empty(t, stdout.String(), "the line goes to stderr, never into --json output")
	assert.Len(t, p.creates, 1)
}
