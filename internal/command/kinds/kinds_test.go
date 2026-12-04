package kinds

import (
	"bytes"
	"errors"
	"net/http"
	"testing"

	"github.com/superfly/fly-go/flaps"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/superfly/flyctl/internal/holos"
)

func TestListTable(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, listTable(&b, []holos.Kind{
		{Name: "app", Description: "An app.", Default: true},
		{Name: "onyx-layer", Root: true},
		{Name: "onyx-preview", Joins: []string{"onyx-layer"}},
	}))
	for _, want := range []string{"app", "yes", "An app.", "root", "joins onyx-layer"} {
		assert.Contains(t, b.String(), want)
	}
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

	b.Reset()
	require.NoError(t, showText(&b, &holos.Kind{Name: "onyx-preview", Joins: []string{"onyx-layer"}}))
	assert.Contains(t, b.String(), "Parameters: none")
	assert.Contains(t, b.String(), "Roots it can join: none yet of kind onyx-layer")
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
