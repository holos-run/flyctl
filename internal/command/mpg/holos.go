package mpg

import (
	"context"
	"fmt"

	"github.com/superfly/flyctl/internal/command"
	"github.com/superfly/flyctl/internal/holos"
)

// The holos-run fork's fly mpg on a Holos platform, whose machines-api
// serves the Managed Postgres calls of the Machines API and of uiex.

// holosSession reports whether flyctl talks to a Machines API other than
// Fly.io's, such as a Holos platform's (holos.OnHolosPlatform). There
// requireMacaroonToken lets the session through: its token is the
// platform's, a JWT with no fm2_ prefix, and the platform checks it on
// each call. On Fly.io it reports false and the check stays as it is.
func holosSession() bool {
	return holos.OnHolosPlatform()
}

// refuseWireGuardOnHolos is the preparer of fly mpg connect and fly mpg
// proxy. Both reach the cluster over the organization's WireGuard network,
// which a Holos platform does not offer, so it refuses them there before
// any call, with a sentence that says what to do instead.
func refuseWireGuardOnHolos(ctx context.Context) (context.Context, error) {
	if !holos.OnHolosPlatform() {
		return ctx, nil
	}

	return ctx, fmt.Errorf("%s reaches the cluster over a WireGuard network, which this platform does not offer. "+
		"Attach the cluster to an app with fly mpg attach, and connect from the app",
		command.FromContext(ctx).CommandPath())
}
