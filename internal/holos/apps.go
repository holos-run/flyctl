package holos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v5"

	"github.com/superfly/fly-go/flaps"
	"github.com/superfly/flyctl/internal/flapsutil"
)

// AppSet is the holos object a Holos platform adds to an app's answer in
// GetApp and ListApps: the app's kind, the root of the set it joined, and,
// in GetApp of a root, the set's members, the layer's own apps among them.
// Fly.io's answers carry none.
type AppSet struct {
	Kind string `json:"kind"`
	Root string `json:"root,omitempty"`
	// Members is set, possibly empty, for a root alone.
	Members *[]Member `json:"members,omitempty"`
}

// Member is a member of a root's set.
type Member struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Serves is set for a member that serves the root's other members.
	Serves bool `json:"serves"`
	// CreatorClient is set for a member the platform's named client made
	// with the root, one of the layer's own apps.
	CreatorClient bool `json:"creator_client"`
}

// IsRoot reports whether s is a root's.
func (s *AppSet) IsRoot() bool { return s != nil && s.Members != nil }

// MemberNames are the names of s's members, each of the layer's own apps
// marked as such, joined by commas, or "none".
func (s *AppSet) MemberNames() string {
	if s == nil || s.Members == nil || len(*s.Members) == 0 {
		return "none"
	}
	names := make([]string, 0, len(*s.Members))
	for _, m := range *s.Members {
		name := m.Name
		if m.CreatorClient {
			name += " (layer)"
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

// GetAppSet returns the holos object of GetApp's answer for app, nil when
// the answer has none.
func GetAppSet(ctx context.Context, client flapsutil.FlapsClient, app string) (*AppSet, error) {
	var out struct {
		Holos *AppSet `json:"holos"`
	}
	if err := send(ctx, client, http.MethodGet, "/apps/"+url.PathEscape(app), nil, &out); err != nil {
		return nil, err
	}
	return out.Holos, nil
}

// app is flaps.App with the holos object.
type app struct {
	flaps.App
	Holos *AppSet `json:"holos"`
}

// ListApps is flaps' ListApps, with the holos object of each app, by name.
// As flaps' does, it retries a page on rate limiting and server errors
// (retryPage) and refuses a cursor the server gives again.
func ListApps(ctx context.Context, client flapsutil.FlapsClient, req flaps.ListAppsRequest) ([]flaps.App, map[string]*AppSet, error) {
	var (
		apps   []flaps.App
		sets   = map[string]*AppSet{}
		cursor string
	)
	for {
		query := url.Values{}
		query.Set("org_slug", req.OrgSlug)
		query.Set("limit", strconv.Itoa(5_000))
		if req.AppRole != "" {
			query.Set("app_role", req.AppRole)
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var page struct {
			Apps       []app   `json:"apps"`
			NextCursor *string `json:"next_cursor"`
		}
		err := retryPage(ctx, func() error {
			page.Apps, page.NextCursor = nil, nil
			return send(ctx, client, http.MethodGet, "/apps?"+query.Encode(), nil, &page)
		})
		if err != nil {
			return nil, nil, err
		}
		for _, a := range page.Apps {
			apps = append(apps, a.App)
			if a.Holos != nil {
				sets[a.Name] = a.Holos
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return apps, sets, nil
		}
		if *page.NextCursor == cursor {
			return nil, nil, fmt.Errorf("listing apps: server returned the same cursor again")
		}
		cursor = *page.NextCursor
	}
}

// retryStatuses are the answers a page is asked for again on, as flaps'
// ListApps does.
var retryStatuses = []int{
	http.StatusTooManyRequests,
	http.StatusInternalServerError,
	http.StatusBadGateway,
	http.StatusServiceUnavailable,
	http.StatusGatewayTimeout,
}

// retryInitial is the first wait before a page is asked for again.
var retryInitial = 100 * time.Millisecond

// retryPage is flaps' retryListAppsPage: op is retried up to three times on
// rate limiting and server errors, with an exponential backoff; any other
// error is returned as is.
func retryPage(ctx context.Context, op func() error) error {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = retryInitial
	bo.MaxInterval = 1 * time.Second
	bo.RandomizationFactor = 0.5
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		err := op()
		var fe *flaps.FlapsError
		if err == nil || (errors.As(err, &fe) && slices.Contains(retryStatuses, fe.ResponseStatusCode)) {
			return struct{}{}, err
		}
		return struct{}{}, backoff.Permanent(err)
	}, backoff.WithBackOff(bo), backoff.WithMaxTries(4))
	return err
}
