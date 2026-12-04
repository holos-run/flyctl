package appconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHolosSection(t *testing.T) {
	cfg, err := LoadConfig("./testdata/holos.toml")
	require.NoError(t, err)
	require.NoError(t, cfg.v2UnmarshalError)
	want := &Holos{
		Kind:   "onyx-preview",
		Root:   "onyx-layer-3f9a",
		Params: map[string]string{"pr": "12", "debug": "true", "tier": "large"},
	}
	assert.Equal(t, want, cfg.Holos)

	raw, err := LoadConfigAsMap("./testdata/holos.toml")
	require.NoError(t, err)
	strict := StrictValidate(raw)
	assert.Empty(t, strict.UnrecognizedSections)
	assert.Empty(t, strict.UnrecognizedKeys)

	// A save keeps the section, with the comment that says which fly
	// reads it, in each format.
	for _, name := range []string{"fly.toml", "fly.json", "fly.yaml"} {
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, cfg.WriteToFile(path))
		again, err := LoadConfig(path)
		require.NoError(t, err)
		assert.Equal(t, want, again.Holos, name)
		if name == "fly.toml" {
			b, err := os.ReadFile(path)
			require.NoError(t, err)
			text := string(b)
			i := strings.Index(text, holosComment+"[holos]\n")
			assert.True(t, i > 0, "the comment is above [holos]:\n%s", text)
			assert.Contains(t, text, `kind = 'onyx-preview'`)
		}
	}
}

func TestNoHolosSection(t *testing.T) {
	cfg, err := LoadConfig("./testdata/full-reference.toml")
	require.NoError(t, err)
	assert.Nil(t, cfg.Holos)
	b, err := cfg.marshalTOML()
	require.NoError(t, err)
	assert.NotContains(t, string(b), "holos")
	assert.True(t, cfg.Holos.IsZero())
}

func TestCommentHolos(t *testing.T) {
	assert.Equal(t, holosComment+"[holos]\nkind = 'app'\n", string(commentHolos([]byte("[holos]\nkind = 'app'\n"))))
	assert.Equal(t, "app = 'a'\n\n"+holosComment+"[holos.params]\n", string(commentHolos([]byte("app = 'a'\n\n[holos.params]\n"))))
	assert.Equal(t, "app = 'a'\n", string(commentHolos([]byte("app = 'a'\n"))))
}
