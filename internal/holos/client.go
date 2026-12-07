// Package holos is the holos-run fork's support for a Holos platform's
// kinds of app: the holos object it adds to CreateApp's body, the calls
// that list and show the kinds, and the choice of a kind, its root and its
// parameters for fly apps create, fly launch and fly deploy. A Holos
// platform answers the Machines API with machines-api; Fly.io's API never
// sees the holos object, which is omitted unless a kind, a root or a
// parameter is set.
package holos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/superfly/fly-go/flaps"
	"github.com/superfly/flyctl/internal/appconfig"
	"github.com/superfly/flyctl/internal/buildinfo"
	"github.com/superfly/flyctl/internal/flapsutil"
	"github.com/superfly/flyctl/internal/requestauth"
)

// Request is the holos object of CreateApp's body.
type Request struct {
	Kind   string            `json:"kind,omitempty"`
	Params map[string]string `json:"params,omitempty"`
	Root   string            `json:"root,omitempty"`
}

// FromConfig is the request the [holos] section of fly.toml makes.
func FromConfig(h *appconfig.Holos) *Request {
	if h.IsZero() {
		return nil
	}
	return &Request{Kind: h.Kind, Params: h.Params, Root: h.Root}
}

// IsZero reports whether r sets nothing.
func (r *Request) IsZero() bool {
	return r == nil || (r.Kind == "" && r.Root == "" && len(r.Params) == 0)
}

// CreateAppRequest is flaps.CreateAppRequest with the holos object, which
// is left out of the JSON when unset.
type CreateAppRequest struct {
	flaps.CreateAppRequest
	Holos *Request `json:"holos,omitempty"`
}

// CreateApp creates the app in, as flaps' CreateApp does, with its holos
// object. With none set, it is flaps' own call.
func CreateApp(ctx context.Context, client flapsutil.FlapsClient, in flaps.CreateAppRequest, h *Request) (*flaps.App, error) {
	if h.IsZero() {
		return client.CreateApp(ctx, in)
	}
	var app flaps.App
	if err := send(ctx, client, http.MethodPost, "/apps?wait=true", CreateAppRequest{CreateAppRequest: in, Holos: h}, &app); err != nil {
		return nil, err
	}
	return &app, nil
}

// Kind is a kind of app, as GET /v1/kinds lists it and GET
// /v1/kinds/<kind> shows it.
type Kind struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Default     bool     `json:"default"`
	Root        bool     `json:"root"`
	Joins       []string `json:"joins,omitempty"`
	// Labels are the labels of the kind's AppKind, such as the capability
	// labels capability.holos.run/sets: "true" the platform puts on it.
	Labels map[string]string `json:"labels,omitempty"`

	// The rest only GET /v1/kinds/<kind> answers.
	Record string  `json:"record,omitempty"`
	Params []Param `json:"params,omitempty"`
	Caps   *Caps   `json:"caps,omitempty"`
	Roots  []Root  `json:"roots,omitempty"`
}

// Param is a parameter of a kind.
type Param struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Default     *string  `json:"default,omitempty"`
	Required    bool     `json:"required"`
	Enum        []string `json:"enum,omitempty"`
}

// Caps are a kind's caps.
type Caps struct {
	CPUs               int32  `json:"cpus"`
	MemoryMB           int32  `json:"memory_mb"`
	Machines           int32  `json:"machines"`
	Records            *int32 `json:"records,omitempty"`
	CountsTowardMember bool   `json:"counts_toward_member"`
}

// Root is a root a member kind may join.
type Root struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// ListKinds returns the platform's ready kinds.
func ListKinds(ctx context.Context, client flapsutil.FlapsClient) ([]Kind, error) {
	return SelectKinds(ctx, client, "")
}

// SelectKinds returns the platform's ready kinds whose labels match
// selector, a Kubernetes label selector such as capability.holos.run/sets,
// sent as GET /v1/kinds's selector query parameter; an empty one selects
// every ready kind. machines-api refuses a selector that does not parse
// with a 400 whose message names it.
func SelectKinds(ctx context.Context, client flapsutil.FlapsClient, selector string) ([]Kind, error) {
	var out struct {
		Kinds []Kind `json:"kinds"`
	}
	path := "/kinds"
	if selector != "" {
		path += "?" + url.Values{"selector": {selector}}.Encode()
	}
	if err := send(ctx, client, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Kinds, nil
}

// ShowKind returns the kind named name.
func ShowKind(ctx context.Context, client flapsutil.FlapsClient, name string) (*Kind, error) {
	var k Kind
	if err := send(ctx, client, http.MethodGet, "/kinds/"+url.PathEscape(name), nil, &k); err != nil {
		return nil, err
	}
	return &k, nil
}

// httpClient sends the calls flaps' client has no method for.
var httpClient = &http.Client{Transport: requestauth.Transport(nil)}

// send makes a Machines API call that flaps' client has no method for,
// with the client's base URL and token, and decodes the answer into out.
// An answer that is not a success is a *flaps.FlapsError, as flaps' own
// calls return.
func send(ctx context.Context, client flapsutil.FlapsClient, method, path string, in, out any) error {
	req, err := client.NewRequest(ctx, method, path, in, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", buildinfo.UserAgent())
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() // skipcq: GO-S2307
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode > 299 {
		return &flaps.FlapsError{
			OriginalError:      apiError(resp.StatusCode, body),
			ResponseStatusCode: resp.StatusCode,
			ResponseBody:       body,
			FlyRequestId:       resp.Header.Get("fly-request-id"),
		}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("failed decoding response: %w", err)
	}
	return nil
}

// apiError is the error of an answer that is not a success: its message,
// as flaps reads it.
func apiError(status int, body []byte) error {
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	switch {
	case json.Unmarshal(body, &e) != nil:
		return fmt.Errorf("request returned non-2xx status: %d: %s", status, body)
	case e.Message != "":
		return errors.New(e.Message)
	case e.Error != "":
		return errors.New(e.Error)
	}
	return fmt.Errorf("request returned non-2xx status: %d", status)
}

// IsNotFound reports whether err is an answer of 404, as from a platform
// that has no kinds, such as Fly.io's.
func IsNotFound(err error) bool {
	var fe *flaps.FlapsError
	return errors.As(err, &fe) && fe.ResponseStatusCode == http.StatusNotFound
}
