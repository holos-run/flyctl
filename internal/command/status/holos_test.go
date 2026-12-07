package status

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/superfly/flyctl/internal/holos"
	"github.com/superfly/flyctl/internal/mock"
	"github.com/superfly/flyctl/internal/render"
)

func appTable(t *testing.T, set *holos.AppSet) string {
	t.Helper()
	fields, headers := appendSet([]string{"pr-12", "test-org"}, []string{"Name", "Owner"}, set)
	var out bytes.Buffer
	require.NoError(t, render.VerticalTable(&out, "App", [][]string{fields}, headers...))
	return out.String()
}

func TestAppTableShowsKindsAndSets(t *testing.T) {
	// Fly.io: no holos object, the table as upstream's.
	stock := appTable(t, nil)
	require.NotContains(t, stock, "Kind")
	require.NotContains(t, stock, "Root")
	require.NotContains(t, stock, "Members")

	member := appTable(t, &holos.AppSet{Kind: "preview", Root: "onyx-layer"})
	require.Regexp(t, `Kind\s+│ preview`, member)
	require.Regexp(t, `Root\s+│ onyx-layer`, member)
	require.NotContains(t, member, "Members")

	layer := appTable(t, &holos.AppSet{Kind: "layer", Members: &[]holos.Member{
		{Name: "onyx-layer-store", Kind: "store", Serves: true, CreatorClient: true},
		{Name: "pr-12", Kind: "preview"},
	}})
	require.Regexp(t, `Kind\s+│ layer`, layer)
	require.NotContains(t, layer, "Root")
	require.Regexp(t, `Members\s+│ onyx-layer-store \(layer\), pr-12`, layer)

	empty := appTable(t, &holos.AppSet{Kind: "layer", Members: &[]holos.Member{}})
	require.Regexp(t, `Members\s+│ none`, empty)

	plain := appTable(t, &holos.AppSet{Kind: "app"})
	require.Regexp(t, `Kind\s+│ app`, plain)
	require.NotContains(t, plain, "Root")
	require.NotContains(t, plain, "Members")
}

// TestAppSetOffHolos: pointed at Fly.io, fly status makes no extra call.
func TestAppSetOffHolos(t *testing.T) {
	t.Setenv("FLY_FLAPS_BASE_URL", "")
	t.Setenv("FLY_APP_DOMAIN", "")
	require.False(t, holos.OnHolosPlatform())
	// mock.FlapsClient panics on any call it is not given a func for.
	require.Nil(t, appSet(context.Background(), &mock.FlapsClient{}, "pr-12"))
}
