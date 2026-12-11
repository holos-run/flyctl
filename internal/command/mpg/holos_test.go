package mpg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"github.com/superfly/flyctl/internal/logger"
	"github.com/superfly/flyctl/internal/metrics"
	"github.com/superfly/flyctl/internal/task"
	"github.com/superfly/flyctl/iostreams"
)

// holosToken is shaped like a Holos platform's token: a JWT, with no fm2_
// prefix, so flyctl parses it as a user token and finds no macaroon.
const holosToken = "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.c2lnbmF0dXJl"

// holosServer answers the calls fly mpg list makes of a Holos platform's
// machines-api: the uiex organization, the Machines API's cluster list and
// the uiex cluster list. Any other call, GraphQL included, fails the test.
func holosServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if got := r.Header.Get("Authorization"); got != "Bearer "+holosToken {
			t.Errorf("%s %s: Authorization %q, want the Holos token", r.Method, r.URL.Path, got)
		}
		w.Header().Set("Content-Type", "application/json")
		var body any
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/organizations/holos":
			body = map[string]any{"organization": map[string]any{
				"id": "holos", "internal_numeric_id": 1, "slug": "holos", "raw_slug": "holos", "name": "Holos",
			}}
		case "GET /v1/postgres":
			if got := r.URL.Query().Get("org_slug"); got != "holos" {
				t.Errorf("GET /v1/postgres: org_slug %q, want holos", got)
			}
			body = map[string]any{"data": []map[string]any{{
				"id": "pg-1", "name": "app-db", "status": "ready", "region": "local", "plan": "basic",
				"attached_apps": []map[string]any{{"name": "web"}},
			}}}
		case "GET /api/v1/organizations/holos/postgres":
			body = map[string]any{"data": []any{}}
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":"not available"}`)
			return
		}
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)

	return srv, &calls
}

// runMPG runs fly mpg with args through every preparer, as the CLI does,
// with the Holos token in FLY_ACCESS_TOKEN and every base URL at srv. holos
// sets FLY_FLAPS_BASE_URL, as kubectl machines env does; without it the
// Machines API is Fly.io's. A command runs only once in a process (metrics
// records its context once), so each runs in a process of its own,
// TestHolosMPGProcess in this test binary. It returns the command's
// output and its error's text, empty when it succeeded.
func runMPG(t *testing.T, srv *httptest.Server, holos bool, args ...string) (string, string) {
	t.Helper()
	flaps := ""
	if holos {
		flaps = srv.URL
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHolosMPGProcess$")
	// flyctl writes its lock files in the working directory when no
	// config directory was initialised, so run the child in a scratch one.
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"HOLOS_MPG_ARGS="+strings.Join(args, "\n"),
		"HOME="+t.TempDir(),
		"FLY_CONFIG_DIR="+t.TempDir(),
		"FLY_ACCESS_TOKEN="+holosToken,
		"FLY_API_TOKEN="+holosToken,
		"FLY_API_BASE_URL="+srv.URL,
		"FLY_UIEX_BASE_URL="+srv.URL,
		"FLY_FLAPS_BASE_URL="+flaps,
		"FLY_APP_DOMAIN=",
		"FLY_NO_UPDATE_CHECK=1",
		"FLY_NO_INCIDENTS_CHECK=1",
	)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		t.Fatal(err)
	}

	return stdout.String(), stderr.String()
}

// TestHolosMPGProcess is runMPG's process: it runs the fly mpg command
// HOLOS_MPG_ARGS names, prints its output to stdout and its error to
// stderr, and exits. Run on its own, it is skipped.
func TestHolosMPGProcess(t *testing.T) {
	args := os.Getenv("HOLOS_MPG_ARGS")
	if args == "" {
		t.Skip("runs only in a process of runMPG's")
	}

	ios, _, out, _ := iostreams.Test()
	ctx := iostreams.NewContext(context.Background(), ios)
	ctx = logger.NewContext(ctx, logger.New(io.Discard, logger.Info, false))
	ctx = task.NewWithContext(ctx)
	ctx = metrics.WithDisableFlushMetrics(ctx)

	// Mirror the global flags from root.New without importing root (which imports mpg).
	root := &cobra.Command{Use: "fly", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP("access-token", "t", "", "")
	root.PersistentFlags().Bool("verbose", false, "")
	root.PersistentFlags().Bool("debug", false, "")
	root.AddCommand(New())
	root.SetArgs(append([]string{"mpg"}, strings.Split(args, "\n")...))
	err := root.ExecuteContext(ctx)

	fmt.Fprint(os.Stdout, out.String())
	if err != nil {
		fmt.Fprint(os.Stderr, err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

// TestHolosTokenListsClusters: on a Holos platform fly mpg list takes the
// platform's token, which has no macaroon, and lists the clusters from
// machines-api. On Fly.io the same token is refused as before.
func TestHolosTokenListsClusters(t *testing.T) {
	srv, calls := holosServer(t)
	out, failed := runMPG(t, srv, true, "list", "--org", "holos")
	require.Empty(t, failed)
	require.Contains(t, out, "pg-1")
	require.Contains(t, out, "app-db")
	require.Contains(t, out, "web")
	require.Contains(t, *calls, "GET /v1/postgres")

	srv, calls = holosServer(t)
	_, failed = runMPG(t, srv, false, "list", "--org", "holos")
	require.Contains(t, failed, "MPG commands require updated tokens")
	require.Empty(t, *calls)
}

// TestHolosRefusesWireGuard: fly mpg connect and fly mpg proxy need the
// organization's WireGuard network, which a Holos platform does not offer,
// so they are refused before any call.
func TestHolosRefusesWireGuard(t *testing.T) {
	for _, sub := range []string{"connect", "proxy"} {
		t.Run(sub, func(t *testing.T) {
			srv, calls := holosServer(t)
			_, failed := runMPG(t, srv, true, sub, "pg-1")
			require.Contains(t, failed, "fly mpg "+sub+" reaches the cluster over a WireGuard network, which this platform does not offer")
			require.Empty(t, *calls)
		})
	}
}
