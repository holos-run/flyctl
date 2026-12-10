package launchdarkly

import (
	"context"
	"net/http"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestNoCommunicationByDefault keeps a rebase on upstream from turning
// LaunchDarkly back on: no client may send a request unless a test sets
// evalURL.
func TestNoCommunicationByDefault(t *testing.T) {
	if evalURL != "" {
		t.Fatalf("evalURL = %q, want it empty", evalURL)
	}

	prev := http.DefaultClient.Transport
	http.DefaultClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("request sent to %s", r.URL.Host)

		return nil, http.ErrUseLastResponse
	})
	t.Cleanup(func() { http.DefaultClient.Transport = prev })

	// Refresh is the request that NewClient, NewServiceClient and their
	// poller make too.
	c := NewOrgClient(7)
	if err := c.Refresh(context.Background()); err != nil {
		t.Errorf("Refresh: %v", err)
	}

	if c.WireGuardTokenModeEnabled() || c.ManagedBuilderEnabled() || c.ManagedPostgresEnabled() {
		t.Error("a flag is on with LaunchDarkly disabled")
	}
}
