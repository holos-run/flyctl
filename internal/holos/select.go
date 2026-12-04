package holos

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/superfly/flyctl/internal/appconfig"
	"github.com/superfly/flyctl/internal/env"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/prompt"
	"github.com/superfly/flyctl/iostreams"
)

// The flags fly apps create and fly launch take.
const (
	KindFlag  = "kind"
	ParamFlag = "param"
	RootFlag  = "root"
)

// Flags are --kind, --param and --root.
func Flags() flag.Set {
	return flag.Set{
		flag.String{
			Name:        KindFlag,
			Description: "The kind of app to create on a Holos platform, as 'fly kinds list' names it. Unset, the platform's default kind",
		},
		flag.StringArray{
			Name:        ParamFlag,
			Description: "A parameter of the kind, as name=value, as 'fly kinds show <kind>' lists them. Can be specified multiple times",
		},
		flag.String{
			Name:        RootFlag,
			Description: "The root app whose set the new app joins, for a kind that joins one",
		},
	}
}

// FromFlags is the request --kind, --param and --root make, nil when
// none is set.
func FromFlags(ctx context.Context) (*Request, error) {
	if !hasFlags(ctx) {
		return nil, nil
	}
	r := &Request{Kind: flag.GetString(ctx, KindFlag), Root: flag.GetString(ctx, RootFlag)}
	params, err := ParseParams(flag.GetStringArray(ctx, ParamFlag))
	if err != nil {
		return nil, err
	}
	r.Params = params
	if r.IsZero() {
		return nil, nil
	}
	return r, nil
}

// hasFlags reports whether ctx carries a command's flags, which a caller
// outside a command, such as a test of upstream's, may not set.
func hasFlags(ctx context.Context) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return flag.FromContext(ctx) != nil
}

// ParseParams reads each name=value of --param.
func ParseParams(kvs []string) (map[string]string, error) {
	if len(kvs) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(kvs))
	for _, kv := range kvs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--param %q is not name=value", kv)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("--param %s is given more than once", k)
		}
		out[k] = v
	}
	return out, nil
}

// Merge is base with each field over sets in place of base's.
func Merge(base, over *Request) *Request {
	if base.IsZero() {
		return over
	}
	out := *base
	if over == nil {
		return &out
	}
	if over.Kind != "" && over.Kind != out.Kind {
		// Another kind: base's parameters and root are not its.
		out = Request{Kind: over.Kind}
	}
	if over.Root != "" {
		out.Root = over.Root
	}
	if len(over.Params) > 0 {
		params := maps.Clone(out.Params)
		if params == nil {
			params = map[string]string{}
		}
		maps.Copy(params, over.Params)
		out.Params = params
	}
	return &out
}

// OnHolosPlatform reports whether flyctl is pointed at a Machines API
// other than Fly.io's, such as a Holos platform's, which `kubectl machines
// env` sets. Only there does fly launch ask the platform for its kinds
// without a flag that names one.
func OnHolosPlatform() bool {
	return env.First("FLY_FLAPS_BASE_URL") != "" || os.Getenv(appconfig.AppDomainEnvKey) != ""
}

// Choose completes r, the kind, the root and the parameters of fly launch,
// from the flags and fly.toml's [holos], against the platform's kinds.
// Interactive, it prompts for the kind when there is more than one, with
// the default kind first, then for the root of a kind that joins one and
// for each required parameter not set. With --yes or no TTY it never
// prompts: the default kind needs nothing, and a kind's root and required
// parameters must come from the flags or fly.toml, or the create refuses
// them with machines-api's sentence. It returns nil, and no
// [holos], on a platform with no kinds, such as Fly.io's.
func Choose(ctx context.Context, r *Request) (*Request, error) {
	if r.IsZero() && !OnHolosPlatform() {
		return nil, nil
	}
	client := flapsutil.ClientFromContext(ctx)
	kinds, err := ListKinds(ctx, client)
	switch {
	case IsNotFound(err) && r.IsZero():
		return nil, nil
	case IsNotFound(err):
		return nil, errors.New("This platform has no kinds of app; drop --kind, --param and --root, and the [holos] section of fly.toml.")
	case err != nil:
		return nil, err
	}
	out := Request{}
	if r != nil {
		out = *r
	}
	io := iostreams.FromContext(ctx)
	interactive := io.IsInteractive() && hasFlags(ctx) && !flag.GetYes(ctx) && !env.IsCI()

	if out.Kind == "" {
		def := defaultKind(kinds)
		switch {
		case len(kinds) > 1 && interactive:
			names := kindNames(kinds, def)
			options := kindOptions(kinds, names)
			i := 0
			if err := prompt.Select(ctx, &i, "Choose the kind of app:", options[0], options...); err != nil {
				return nil, err
			}
			out.Kind = names[i]
		case def != "":
			out.Kind = def
		case len(kinds) == 1:
			out.Kind = kinds[0].Name
		default:
			return nil, errors.New("This platform marks no kind of app as its default; choose one with --kind, as fly kinds list names them.")
		}
	}

	if !interactive {
		// No prompts: the create is the one check of the root and the
		// parameters, and its refusal is machines-api's own sentence.
		return &out, nil
	}
	kind, err := ShowKind(ctx, client, out.Kind)
	if err != nil {
		return nil, err
	}
	if len(kind.Joins) > 0 && out.Root == "" {
		if len(kind.Roots) == 0 {
			return nil, fmt.Errorf("kind %s joins a root, and there is none yet of kind %s to join", kind.Name, strings.Join(kind.Joins, " or "))
		}
		options := make([]string, len(kind.Roots))
		for i, root := range kind.Roots {
			options[i] = fmt.Sprintf("%s (%s)", root.Name, root.Kind)
		}
		i := 0
		if err := prompt.Select(ctx, &i, fmt.Sprintf("Choose the root app that %s joins:", kind.Name), options[0], options...); err != nil {
			return nil, err
		}
		out.Root = kind.Roots[i].Name
	}
	for _, p := range kind.Params {
		if _, set := out.Params[p.Name]; set || !p.Required {
			continue
		}
		var v string
		msg := fmt.Sprintf("%s (%s, %s):", p.Name, p.Type, p.Description)
		if len(p.Enum) > 0 {
			i := 0
			if err := prompt.Select(ctx, &i, msg, p.Enum[0], p.Enum...); err != nil {
				return nil, err
			}
			v = p.Enum[i]
		} else if err := prompt.String(ctx, &v, msg, "", true); err != nil {
			return nil, err
		}
		if out.Params == nil {
			out.Params = map[string]string{}
		} else {
			out.Params = maps.Clone(out.Params)
		}
		out.Params[p.Name] = v
	}
	return &out, nil
}

// defaultKind is the name of the one kind marked default, or of app, or
// empty.
func defaultKind(kinds []Kind) string {
	var marked []string
	for _, k := range kinds {
		if k.Default {
			marked = append(marked, k.Name)
		}
	}
	if len(marked) == 1 {
		return marked[0]
	}
	for _, k := range kinds {
		if k.Name == "app" {
			return k.Name
		}
	}
	return ""
}

// kindNames are the kinds' names, def first.
func kindNames(kinds []Kind, def string) []string {
	names := make([]string, 0, len(kinds))
	for _, k := range kinds {
		names = append(names, k.Name)
	}
	slices.SortStableFunc(names, func(a, b string) int {
		switch {
		case a == def:
			return -1
		case b == def:
			return 1
		}
		return 0
	})
	return names
}

// kindOptions are the prompt's lines for the kinds names lists.
func kindOptions(kinds []Kind, names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n
		for _, k := range kinds {
			if k.Name == n && k.Description != "" {
				out[i] = n + ": " + k.Description
			}
		}
	}
	return out
}

// ToConfig is the [holos] section r makes.
func (r *Request) ToConfig() *appconfig.Holos {
	if r.IsZero() {
		return nil
	}
	return &appconfig.Holos{Kind: r.Kind, Root: r.Root, Params: r.Params}
}
