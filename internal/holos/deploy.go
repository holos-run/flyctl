package holos

import (
	"context"
	"errors"
	"fmt"

	"github.com/superfly/fly-go/flaps"
	"github.com/superfly/flyctl/internal/appconfig"
	"github.com/superfly/flyctl/internal/config"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/prompt"
	"github.com/superfly/flyctl/internal/requestauth"
	"github.com/superfly/flyctl/internal/uiexutil"
	"github.com/superfly/flyctl/iostreams"
)

// EnsureApp creates appName from cfg's [holos] section when the app does
// not exist, for fly deploy, and says so in one line, such as "Creating
// app pr-12 of kind onyx-preview in set onyx-layer-3f9a". Without a
// [holos] kind it does nothing, and fly deploy goes on as upstream's does.
func EnsureApp(ctx context.Context, cfg *appconfig.Config, appName string) error {
	if cfg == nil || cfg.Holos.IsZero() || cfg.Holos.Kind == "" || appName == "" {
		return nil
	}
	client := flapsutil.ClientFromContext(ctx)
	_, err := client.GetApp(ctx, appName)
	switch {
	case err == nil:
		return nil
	case !IsNotFound(err):
		return err
	}
	slug, orgID, err := organization(ctx)
	if err != nil {
		return err
	}
	h := FromConfig(cfg.Holos)
	line := fmt.Sprintf("Creating app %s of kind %s", appName, h.Kind)
	if h.Root != "" {
		line += " in set " + h.Root
	}
	fmt.Fprintln(iostreams.FromContext(ctx).ErrOut, line)

	ctx = requestauth.WithOrganizations(ctx, orgID)
	app, err := CreateApp(ctx, client, flaps.CreateAppRequest{Name: appName, Org: slug}, h)
	if err != nil {
		return err
	}
	return client.WaitForApp(ctx, app.Name)
}

// organization is the organization fly deploy creates an app in: FLY_ORG,
// or the one organization the person is in, or the one they choose.
func organization(ctx context.Context) (string, uint64, error) {
	orgs, err := uiexutil.ClientFromContext(ctx).ListOrganizations(ctx, false)
	if err != nil {
		return "", 0, err
	}
	if slug := config.FromContext(ctx).Organization; slug != "" {
		for _, o := range orgs {
			if o.Slug == slug {
				return o.Slug, o.InternalNumericID, nil
			}
		}
		return "", 0, fmt.Errorf("organization %s not found", slug)
	}
	if len(orgs) == 1 {
		return orgs[0].Slug, orgs[0].InternalNumericID, nil
	}
	org, err := prompt.SelectOrg(ctx, orgs)
	if prompt.IsNonInteractive(err) {
		return "", 0, errors.New("You are in more than one organization; set FLY_ORG to the one to create the app in.")
	}
	if err != nil {
		return "", 0, err
	}
	return org.Slug, org.InternalNumericID, nil
}
