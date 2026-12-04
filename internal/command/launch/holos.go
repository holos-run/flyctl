package launch

import (
	"context"

	"github.com/superfly/flyctl/internal/appconfig"
	"github.com/superfly/flyctl/internal/holos"
)

// chooseKind is the holos-run fork's choice of the kind of app fly launch
// creates on a Holos platform: --kind, --param and --root over the
// [holos] section of the plan's fly.toml, or of the fly.toml launch found,
// completed by holos.Choose, which prompts for what is missing. The choice
// is written to the plan's [holos] section, so the fly.toml launch writes
// keeps it. It is nil, and the create is upstream's, on Fly.io.
func (state *launchState) chooseKind(ctx context.Context) (*holos.Request, error) {
	section := state.appConfig.Holos
	if section.IsZero() {
		if existing := appconfig.ConfigFromContext(ctx); existing != nil {
			section = existing.Holos
		}
	}
	flags, err := holos.FromFlags(ctx)
	if err != nil {
		return nil, err
	}
	kind, err := holos.Choose(ctx, holos.Merge(holos.FromConfig(section), flags))
	if err != nil {
		return nil, err
	}
	state.appConfig.Holos = kind.ToConfig()
	return kind, nil
}

// keepKindFlags writes --kind, --param and --root to the plan's [holos]
// section when fly launch creates no app, as with --no-create or a plan
// step other than create, so that fly deploy creates the app of that kind.
// It asks nothing of the platform and never prompts.
func (state *launchState) keepKindFlags(ctx context.Context) error {
	flags, err := holos.FromFlags(ctx)
	if err != nil || flags == nil {
		return err
	}
	state.appConfig.Holos = holos.Merge(holos.FromConfig(state.appConfig.Holos), flags).ToConfig()
	return nil
}
