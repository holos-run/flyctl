package apps

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	fly "github.com/superfly/fly-go"
	"github.com/superfly/fly-go/flaps"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/holos"
	"github.com/superfly/flyctl/internal/requestauth"
	"github.com/superfly/flyctl/internal/sort"
	"github.com/superfly/flyctl/internal/uiex"
	"github.com/superfly/flyctl/internal/uiexutil"
	"github.com/superfly/flyctl/iostreams"
	"github.com/superfly/flyctl/terminal"

	"github.com/superfly/flyctl/internal/command"
	"github.com/superfly/flyctl/internal/config"
	"github.com/superfly/flyctl/internal/flag"
	"github.com/superfly/flyctl/internal/format"
	"github.com/superfly/flyctl/internal/render"
)

func newList() *cobra.Command {
	const (
		long = `List the applications currently
available to this user. The list includes applications
from all the organizations the user is a member of. The list shows
the name, owner (org), status, and date/time of latest deploy for each app.
Apps on a non-default network also show the network name.
On a Holos platform, apps also show their kind and the root of the
set they joined.
`
		short = "List applications."
	)

	cmd := command.New("list", short, long, runList,
		command.RequireSession,
	)

	flag.Add(cmd, flag.JSONOutput())
	flag.Add(cmd, flag.Org())
	flag.Add(cmd, flag.Bool{
		Name:        "quiet",
		Shorthand:   "q",
		Description: "Only list app names",
	})

	cmd.Aliases = []string{"ls"}

	return cmd
}

func runList(ctx context.Context) (err error) {
	silence := flag.GetBool(ctx, "quiet")
	cfg := config.FromContext(ctx)
	apps, err := getApps(ctx, flag.GetOrg(ctx))
	if err != nil {
		return
	}

	out := iostreams.FromContext(ctx).Out
	if cfg.JSONOutput {
		return render.JSON(out, apps)
	}

	if len(apps) == 0 {
		if !silence {
			fmt.Fprintln(out, "No apps found")
		}

		return nil
	}

	verbose := flag.GetBool(ctx, "verbose")

	rows := make([][]string, 0, len(apps))
	if silence {
		for _, app := range apps {
			rows = append(rows, []string{app.Name})
		}
		_ = render.Table(out, "", rows)

		return
	}
	showNetwork, showKind, showRoot := false, false, false
	for _, app := range apps {
		showNetwork = showNetwork || app.Network != ""
		showKind = showKind || app.Kind != ""
		showRoot = showRoot || app.Root != ""
	}

	for _, app := range apps {
		latestDeploy := ""
		if app.Deployed && app.CurrentRelease != nil {
			latestDeploy = format.RelativeTime(app.CurrentRelease.CreatedAt)
		}

		if !verbose && strings.HasPrefix(app.Name, "flyctl-interactive-shells-") {
			app.Name = "(interactive shells app)"
		}

		row := []string{
			app.Name,
			app.Organization.Slug,
			app.Status,
		}
		if showNetwork {
			row = append(row, app.Network)
		}
		if showKind {
			row = append(row, app.Kind)
		}
		if showRoot {
			row = append(row, app.Root)
		}
		rows = append(rows, append(row, latestDeploy))
	}

	headers := []string{"Name", "Owner", "Status"}
	if showNetwork {
		headers = append(headers, "Network")
	}
	if showKind {
		headers = append(headers, "Kind")
	}
	if showRoot {
		headers = append(headers, "Root")
	}
	headers = append(headers, "Latest Deploy")

	_ = render.Table(out, "", rows, headers...)

	return
}

// listedApp is an app fly apps list shows: fly.App, with the kind and the
// root of its set on a Holos platform, which are left out of the JSON when
// unset, as they always are on Fly.io.
type listedApp struct {
	fly.App
	Kind string `json:",omitempty"`
	Root string `json:",omitempty"`
}

// listApps is flaps' ListApps, with each app's kind and set on a Holos
// platform, where machines-api adds them to its answer (holos.ListApps).
func listApps(ctx context.Context, client flapsutil.FlapsClient, req flaps.ListAppsRequest) ([]flaps.App, map[string]*holos.AppSet, error) {
	if !holos.OnHolosPlatform() {
		apps, err := client.ListApps(ctx, req)
		return apps, nil, err
	}
	return holos.ListApps(ctx, client, req)
}

// getApps lists the apps the user can see, or only those in orgSlug when it
// is set, through Flaps. The latest deploy time comes from the ui-ex
// current-release timestamps, one request for every app in the listed orgs.
func getApps(ctx context.Context, orgSlug string) ([]listedApp, error) {
	flapsClient := flapsutil.ClientFromContext(ctx)
	uiexClient := uiexutil.ClientFromContext(ctx)

	// Flaps reports raw org slugs; show the slug the user knows the org by,
	// which is "personal" for their personal org, as the GraphQL listing did.
	//
	// releaseOrgSlug narrows the current-release timestamps request to one
	// org. It stays empty when listing every org. It is the org's raw slug
	// because "personal" is a flyctl alias, not a slug the API knows.
	var orgs []uiex.Organization
	var releaseOrgSlug string
	releaseCtx := ctx
	if orgSlug == "" {
		var err error
		if orgs, err = uiexClient.ListOrganizations(ctx, false); err != nil {
			return nil, err
		}
	} else {
		org, err := uiexClient.GetOrganization(ctx, orgSlug)
		if err != nil {
			return nil, err
		}
		orgs = []uiex.Organization{*org}
		releaseOrgSlug = org.RawSlug
		releaseCtx = requestauth.WithOrganizations(ctx, org.InternalNumericID)
	}
	// The GraphQL listing grouped apps by org, personal org first, and
	// sorted by name within each org; keep that order.
	sort.OrganizationsByTypeAndName(orgs)
	slugByRawSlug := make(map[string]string, len(orgs))
	for _, org := range orgs {
		slugByRawSlug[org.RawSlug] = org.Slug
	}

	// Without the org filter the server computes timestamps for every app on
	// the token, which for a member of a very large org can take longer than
	// the API's request timeout. The timestamps only fill the "Latest Deploy"
	// column, so if the request fails anyway, warn and list the apps without
	// it rather than fail.
	releaseTimes, err := uiexClient.GetAllAppsCurrentReleaseTimestamps(releaseCtx, releaseOrgSlug)
	if err != nil {
		terminal.Warnf("Could not fetch latest deploy times: %v\n", err)
		releaseTimes = nil
	}

	apps := []listedApp{}
	for _, org := range orgs {
		flapsApps, sets, err := listApps(requestauth.WithOrganizations(ctx, org.InternalNumericID), flapsClient, flaps.ListAppsRequest{OrgSlug: org.Slug})
		if err != nil {
			return nil, err
		}
		slices.SortFunc(flapsApps, func(a, b flaps.App) int { return cmp.Compare(a.Name, b.Name) })

		for _, app := range flapsApps {
			// The GraphQL app ID is the app name.
			out := fly.App{
				ID:       app.Name,
				Name:     app.Name,
				Deployed: app.Deployed(),
				Status:   app.Status,
				Network:  flapsutil.NetworkName(&app),
				Organization: fly.Organization{
					Slug: cmp.Or(slugByRawSlug[app.Organization.Slug], app.Organization.Slug),
					Name: app.Organization.Name,
				},
			}
			if releaseTimes != nil {
				if createdAt, ok := (*releaseTimes)[app.Name]; ok && !createdAt.IsZero() {
					out.CurrentRelease = &fly.Release{CreatedAt: createdAt}
				}
			}
			listed := listedApp{App: out}
			if set := sets[app.Name]; set != nil {
				listed.Kind, listed.Root = set.Kind, set.Root
			}
			apps = append(apps, listed)
		}
	}

	return apps, nil
}
