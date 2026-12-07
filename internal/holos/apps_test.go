package holos

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/superfly/fly-go/flaps"
	"github.com/superfly/flyctl/internal/flapsutil"
)

// appsAPI answers GetApp and ListApps as machines-api does, with a holos
// object on the layer and its member, and none on a plain app.
func appsAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/apps":
		_, _ = w.Write([]byte(`{"apps":[
			{"name":"onyx-layer","status":"deployed","organization":{"slug":"test-org"},"holos":{"kind":"layer"}},
			{"name":"pr-12","status":"deployed","organization":{"slug":"test-org"},"holos":{"kind":"preview","root":"onyx-layer"}},
			{"name":"plain","status":"pending","organization":{"slug":"test-org"}}
		],"next_cursor":null}`))
	case "/v1/apps/onyx-layer":
		_, _ = w.Write([]byte(`{"name":"onyx-layer","holos":{"kind":"layer","members":[
			{"name":"onyx-layer-store","kind":"store","serves":true,"creator_client":true},
			{"name":"pr-12","kind":"preview"}]}}`))
	case "/v1/apps/pr-12":
		_, _ = w.Write([]byte(`{"name":"pr-12","holos":{"kind":"preview","root":"onyx-layer"}}`))
	case "/v1/apps/plain":
		_, _ = w.Write([]byte(`{"name":"plain","status":"pending"}`))
	default:
		http.NotFound(w, r)
	}
}

func TestGetAppSet(t *testing.T) {
	ctx := testContext(t, http.HandlerFunc(appsAPI))
	client := flapsutil.ClientFromContext(ctx)

	layer, err := GetAppSet(ctx, client, "onyx-layer")
	require.NoError(t, err)
	require.True(t, layer.IsRoot())
	require.Equal(t, "layer", layer.Kind)
	require.Equal(t, "onyx-layer-store (layer), pr-12", layer.MemberNames())

	member, err := GetAppSet(ctx, client, "pr-12")
	require.NoError(t, err)
	require.False(t, member.IsRoot())
	require.Equal(t, &AppSet{Kind: "preview", Root: "onyx-layer"}, member)

	plain, err := GetAppSet(ctx, client, "plain")
	require.NoError(t, err)
	require.Nil(t, plain)

	_, err = GetAppSet(ctx, client, "nope")
	require.True(t, IsNotFound(err))

	empty := &AppSet{Kind: "layer", Members: &[]Member{}}
	require.True(t, empty.IsRoot())
	require.Equal(t, "none", empty.MemberNames())
}

func TestListApps(t *testing.T) {
	ctx := testContext(t, http.HandlerFunc(appsAPI))
	apps, sets, err := ListApps(ctx, flapsutil.ClientFromContext(ctx), flaps.ListAppsRequest{OrgSlug: "test-org"})
	require.NoError(t, err)
	require.Len(t, apps, 3)
	require.Equal(t, "pr-12", apps[1].Name)
	require.True(t, apps[1].Deployed())
	require.Equal(t, map[string]*AppSet{
		"onyx-layer": {Kind: "layer"},
		"pr-12":      {Kind: "preview", Root: "onyx-layer"},
	}, sets)
}

// TestListAppsRetries: a page answered with 429 or a 5xx is asked for
// again, as flaps' ListApps does; a 404 is not, and a repeated cursor is an
// error.
func TestListAppsRetries(t *testing.T) {
	retryInitial = time.Millisecond
	t.Cleanup(func() { retryInitial = 100 * time.Millisecond })
	var calls atomic.Int32
	ctx := testContext(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			appsAPI(w, r)
		}
	}))
	apps, _, err := ListApps(ctx, flapsutil.ClientFromContext(ctx), flaps.ListAppsRequest{OrgSlug: "test-org"})
	require.NoError(t, err)
	require.Len(t, apps, 3)
	require.EqualValues(t, 3, calls.Load())

	calls.Store(0)
	ctx = testContext(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	}))
	_, _, err = ListApps(ctx, flapsutil.ClientFromContext(ctx), flaps.ListAppsRequest{OrgSlug: "test-org"})
	require.True(t, IsNotFound(err))
	require.EqualValues(t, 1, calls.Load())

	ctx = testContext(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"apps":[{"name":"a"}],"next_cursor":"c1"}`))
	}))
	_, _, err = ListApps(ctx, flapsutil.ClientFromContext(ctx), flaps.ListAppsRequest{OrgSlug: "test-org"})
	require.ErrorContains(t, err, "same cursor again")
}
