package launch

import (
	"context"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/superfly/flyctl/internal/appconfig"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/holos"
)

// TestKeepKindFlags writes the kind flags to [holos] when launch creates no
// app, over what the plan's fly.toml already says.
func TestKeepKindFlags(t *testing.T) {
	cmd := &cobra.Command{}
	flag.Add(cmd, holos.Flags())
	require.NoError(t, cmd.ParseFlags([]string{"--root", "onyx-layer-3f9a", "--param", "pr=12"}))
	ctx := flag.NewContext(context.Background(), cmd.Flags())

	state := &launchState{appConfig: appconfig.NewConfig()}
	state.appConfig.Holos = &appconfig.Holos{Kind: "preview", Params: map[string]string{"tier": "large"}}
	require.NoError(t, state.keepKindFlags(ctx))
	assert.Equal(t, &appconfig.Holos{Kind: "preview", Root: "onyx-layer-3f9a", Params: map[string]string{"pr": "12", "tier": "large"}}, state.appConfig.Holos)

	cmd = &cobra.Command{}
	flag.Add(cmd, holos.Flags())
	state = &launchState{appConfig: appconfig.NewConfig()}
	require.NoError(t, state.keepKindFlags(flag.NewContext(context.Background(), cmd.Flags())))
	assert.Nil(t, state.appConfig.Holos, "no flags, no [holos]")
}
