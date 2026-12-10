package kinds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/superfly/fly-go/flaps"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/superfly/flyctl/internal/config"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/holos"
	"github.com/superfly/flyctl/iostreams"
)

func TestListTable(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, listTable(&b, []holos.Kind{
		{Name: "app", Description: "An app.", Default: true},
		{Name: "onyx-layer", Root: true, Labels: map[string]string{"capability.holos.run/sets": "true", "provider.holos.run/name": "machinesAPI"}},
		{Name: "onyx-preview", Joins: []string{"onyx-layer"}, Labels: map[string]string{
			"capability.holos.run/sleep-wake": "true", "capability.holos.run/sets": "true", "capability.holos.run/gpu": "false",
		}},
	}))
	for _, want := range []string{"app", "yes", "An app.", "root", "joins onyx-layer", "CAPABILITIES", "sets, sleep-wake"} {
		assert.Contains(t, b.String(), want)
	}
	assert.NotContains(t, b.String(), "gpu", "a capability label that is not true is not a capability")
	assert.NotContains(t, b.String(), "machinesAPI", "the table shows only the capabilities")
}

func TestShowText(t *testing.T) {
	two, max := "2", int32(8)
	var b bytes.Buffer
	require.NoError(t, showText(&b, &holos.Kind{
		Name: "onyx-preview", Record: "Preview", Joins: []string{"onyx-layer"},
		Params: []holos.Param{
			{Name: "pr", Type: "integer", Description: "The pull request.", Required: true},
			{Name: "replicas", Type: "integer", Description: "Workers.", Default: &two},
			{Name: "tier", Type: "string", Description: "Size.", Enum: []string{"small", "large"}},
		},
		Caps:  &holos.Caps{CPUs: 4, MemoryMB: 8192, Machines: 6, Records: &max},
		Roots: []holos.Root{{Name: "onyx-layer-3f9a", Kind: "onyx-layer"}},
	}))
	for _, want := range []string{"onyx-preview", "joins onyx-layer", "required", "default 2", "string (small, large)", "8192", "Roots it can join", "onyx-layer-3f9a"} {
		assert.Contains(t, b.String(), want)
	}

	assert.Contains(t, b.String(), "Labels: none")

	b.Reset()
	require.NoError(t, showText(&b, &holos.Kind{Name: "onyx-preview", Joins: []string{"onyx-layer"},
		Labels: map[string]string{"capability.holos.run/sets": "true", "provider.holos.run/name": "machinesAPI"}}))
	for _, want := range []string{"Labels", "capability.holos.run/sets", "true", "provider.holos.run/name", "machinesAPI"} {
		assert.Contains(t, b.String(), want)
	}
	assert.Contains(t, b.String(), "Parameters: none")
	assert.Contains(t, b.String(), "Roots it can join: none yet of kind onyx-layer")
}

// A row padded to the width of a long description wraps onto a blank line in
// a terminal no wider than the description's row.
func TestShowTextDoesNotPadLines(t *testing.T) {
	long := "An Onyx preview that holds no data and joins a persistence layer, from the holos-run/onyx-foss fork's fly.preview.toml: fly launch --kind onyx-preview --root <layer>."
	var b bytes.Buffer
	require.NoError(t, showText(&b, &holos.Kind{
		Name: "onyx-preview", Description: long, Record: "OnyxPreview",
		Params: []holos.Param{
			{Name: "pr", Type: "integer", Description: long},
			{Name: "tier", Type: "string", Description: "Size."},
		},
	}))
	assert.Contains(t, b.String(), long)
	for line := range strings.Lines(b.String()) {
		line = strings.TrimSuffix(line, "\n")
		assert.Equal(t, strings.TrimRight(line, " "), line)
	}
}

func TestNotHolos(t *testing.T) {
	refusal := &flaps.FlapsError{ResponseStatusCode: http.StatusNotFound, OriginalError: errors.New("No kind onyx-previw on this platform; run fly kinds list.")}
	assert.EqualError(t, notHolos(refusal, false), "No kind onyx-previw on this platform; run fly kinds list.")
	assert.Contains(t, notHolos(refusal, true).Error(), "needs a Holos platform")
	fly := &flaps.FlapsError{ResponseStatusCode: http.StatusNotFound, OriginalError: errors.New("Not Found")}
	assert.Contains(t, notHolos(fly, false).Error(), "needs a Holos platform")
	other := errors.New("boom")
	assert.Equal(t, other, notHolos(other, false))
}

// kindsPlatform answers GET /v1/kinds as machines-api does, recording the
// selector each call sends.
type kindsPlatform struct {
	selectors []string
}

func (p *kindsPlatform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet || r.URL.Path != "/v1/kinds" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	selector := r.URL.Query().Get("selector")
	p.selectors = append(p.selectors, selector)
	switch selector {
	case "":
		_ = json.NewEncoder(w).Encode(map[string]any{"kinds": []holos.Kind{
			{Name: "app", Default: true},
			{Name: "layer", Root: true, Labels: map[string]string{"capability.holos.run/sets": "true"}},
		}})
	case "capability.holos.run/sets":
		_ = json.NewEncoder(w).Encode(map[string]any{"kinds": []holos.Kind{
			{Name: "layer", Root: true, Labels: map[string]string{"capability.holos.run/sets": "true"}},
		}})
	default:
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": `The selector is not a label selector; run fly kinds list --selector with one such as capability.holos.run/sets or provider.holos.run/name=machinesAPI.`})
	}
}

// listContext is the context of fly kinds list with args, against p.
func listContext(t *testing.T, p http.Handler, jsonOutput bool, args ...string) (context.Context, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	t.Setenv("FLY_FLAPS_BASE_URL", srv.URL)
	ctx := context.Background()
	client, err := flaps.NewWithOptions(ctx, flaps.NewClientOpts{})
	require.NoError(t, err)
	ctx = flapsutil.NewContextWithClient(ctx, client)
	streams, _, out, _ := iostreams.Test()
	ctx = iostreams.NewContext(ctx, streams)
	ctx = config.NewContext(ctx, &config.Config{JSONOutput: jsonOutput})
	cmd := newList()
	require.NoError(t, cmd.ParseFlags(args))
	return flag.NewContext(ctx, cmd.Flags()), out
}

func TestListSelector(t *testing.T) {
	p := &kindsPlatform{}

	ctx, out := listContext(t, p, false, "-l", "capability.holos.run/sets")
	require.NoError(t, runList(ctx))
	assert.Equal(t, []string{"capability.holos.run/sets"}, p.selectors, "the selector is sent as the selector query parameter")
	assert.Contains(t, out.String(), "layer")
	assert.Contains(t, out.String(), "sets")
	assert.NotContains(t, out.String(), "app ")

	ctx, out = listContext(t, p, true, "--selector", "capability.holos.run/sets")
	require.NoError(t, runList(ctx))
	var kinds []holos.Kind
	require.NoError(t, json.Unmarshal(out.Bytes(), &kinds))
	assert.Equal(t, []holos.Kind{{Name: "layer", Root: true, Labels: map[string]string{"capability.holos.run/sets": "true"}}}, kinds, "--json shows the labels")

	ctx, _ = listContext(t, p, false)
	require.NoError(t, runList(ctx))
	assert.Equal(t, "", p.selectors[len(p.selectors)-1], "no selector, none sent")

	// The server's refusal of a selector reaches the person unchanged.
	ctx, _ = listContext(t, p, false, "-l", "a=b=c")
	err := runList(ctx)
	assert.EqualError(t, err, `The selector is not a label selector; run fly kinds list --selector with one such as capability.holos.run/sets or provider.holos.run/name=machinesAPI.`)
	assert.Equal(t, "a=b=c", p.selectors[len(p.selectors)-1], "the selector is sent URL-encoded and decoded whole")
}
