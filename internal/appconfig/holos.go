package appconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// Holos is the [holos] section of fly.toml, which only the holos-run fork
// of flyctl reads: the kind of app to create on a Holos platform, the root
// app whose set it joins, and the kind's parameters. `fly launch` writes it,
// and `fly deploy` creates a missing app from it. A stock flyctl drops the
// section when it loads fly.toml and erases it when it saves one.
type Holos struct {
	// Kind is the kind of app, as `fly kinds list` names it.
	Kind string `toml:"kind,omitempty" json:"kind,omitempty"`
	// Root is the app whose set this app joins, for a kind that joins one.
	Root string `toml:"root,omitempty" json:"root,omitempty"`
	// Params are the kind's parameters, as `fly kinds show <kind>` lists
	// them, each written as --param takes it.
	Params map[string]string `toml:"params,omitempty" json:"params,omitempty"`
}

// IsZero reports whether h sets nothing.
func (h *Holos) IsZero() bool {
	return h == nil || (h.Kind == "" && h.Root == "" && len(h.Params) == 0)
}

// UnmarshalJSON reads the section, taking a parameter written in fly.toml
// as a number or a boolean as the text --param would take.
func (h *Holos) UnmarshalJSON(b []byte) error {
	var raw struct {
		Kind   string         `json:"kind"`
		Root   string         `json:"root"`
		Params map[string]any `json:"params"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	h.Kind, h.Root, h.Params = raw.Kind, raw.Root, nil
	for k, v := range raw.Params {
		if h.Params == nil {
			h.Params = map[string]string{}
		}
		switch v := v.(type) {
		case string:
			h.Params[k] = v
		case json.Number:
			h.Params[k] = v.String()
		case bool:
			h.Params[k] = strconv.FormatBool(v)
		default:
			return fmt.Errorf("[holos.params] %s is not a string, a number or a boolean", k)
		}
	}
	return nil
}

// holosComment is the comment written above the [holos] section.
const holosComment = "# [holos] says which kind of app to create on a Holos platform. Only the\n" +
	"# holos-run fly (github.com/holos-run/flyctl) reads it; a stock flyctl\n" +
	"# ignores it and drops it when it saves this file.\n"

// commentHolos adds holosComment above the [holos] section of a TOML
// encoding of a Config.
func commentHolos(b []byte) []byte {
	for _, head := range []string{"[holos]", "[holos.params]"} {
		i := bytes.Index(b, []byte("\n"+head+"\n"))
		if i < 0 && bytes.HasPrefix(b, []byte(head+"\n")) {
			i = -1
		} else if i < 0 {
			continue
		}
		out := make([]byte, 0, len(b)+len(holosComment)+1)
		out = append(out, b[:i+1]...)
		out = append(out, holosComment...)
		return append(out, b[i+1:]...)
	}
	return b
}
