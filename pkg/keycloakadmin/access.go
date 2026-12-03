package keycloakadmin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The read roles a monitoring client needs in each realm it monitors. They
// come from the realm's realm-management client, or from the <realm>-realm
// client when the monitoring client is registered in master.
const (
	RoleViewRealm             = "view-realm"
	RoleViewUsers             = "view-users"
	RoleViewClients           = "view-clients"
	RoleViewEvents            = "view-events"
	RoleViewIdentityProviders = "view-identity-providers"
)

// MonitoringRoles lists the roles in the order they are reported.
var MonitoringRoles = []string{
	RoleViewRealm,
	RoleViewUsers,
	RoleViewClients,
	RoleViewEvents,
	RoleViewIdentityProviders,
}

// RealmAccess is what the client can read in one realm.
type RealmAccess struct {
	Realm string `json:"realm"`
	// MissingRoles are roles Keycloak refused, or answered without, as it
	// does for a client that lacks them.
	MissingRoles []string `json:"missing_roles"`
	// UncheckedRoles are roles whose call failed for another reason, such as
	// a timeout, so nothing is known about them.
	UncheckedRoles []string `json:"unchecked_roles,omitempty"`
}

// AccessReport is what the client can read in the realms Keycloak lists for
// it. A realm where the client holds no role at all is not listed, so it
// cannot appear here.
type AccessReport struct {
	// CanListRealms is false when Keycloak refused the realm list, which it
	// does for a client without any admin role.
	CanListRealms bool `json:"can_list_realms"`
	// TokenRejected is true when Keycloak answered the realm list with 401
	// although it issued the token, as Red Hat build of Keycloak 26.6.9 and
	// later do for a client without the kc-admin-api client scope. Every
	// Admin API call then fails, whatever roles the client holds.
	TokenRejected bool          `json:"token_rejected,omitempty"`
	Realms        []RealmAccess `json:"realms"`
}

// accessCheckConcurrency bounds the realms checked at once.
const accessCheckConcurrency = 8

// maxAccessReplyBytes bounds a reply read by the access check; the calls ask
// for one item at most.
const maxAccessReplyBytes = 1 << 20

var (
	errAccessRefused = errors.New("refused")
	errTokenRejected = errors.New("token rejected")
)

type listedRealm struct {
	name     string
	readable bool
}

// CheckMonitoringAccess finds the monitoring roles the client lacks in each
// realm it can see, by making the calls the monitors make and reading
// Keycloak's answers. It only reads, one item per call at most.
//
// It returns an error only when the realm list fails for a reason other than
// a refusal; a refused realm list is reported as CanListRealms false.
func (c *Client) CheckMonitoringAccess(ctx context.Context) (*AccessReport, error) {
	realms, err := c.listRealmsForAccess(ctx)
	if errors.Is(err, errAccessRefused) {
		return &AccessReport{CanListRealms: false, Realms: []RealmAccess{}}, nil
	}
	if errors.Is(err, errTokenRejected) {
		return &AccessReport{CanListRealms: false, TokenRejected: true, Realms: []RealmAccess{}}, nil
	}
	if err != nil {
		return nil, err
	}

	out := make([]RealmAccess, len(realms))
	sem := make(chan struct{}, accessCheckConcurrency)
	var wg sync.WaitGroup
	for i, realm := range realms {
		wg.Add(1)
		go func(i int, realm listedRealm) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = c.checkRealmAccess(ctx, realm)
		}(i, realm)
	}
	wg.Wait()

	sort.Slice(out, func(a, b int) bool { return out[a].Realm < out[b].Realm })
	return &AccessReport{CanListRealms: true, Realms: out}, nil
}

// listRealmsForAccess reads the realm list as the realm monitor does. Without
// view-realm, Keycloak lists a realm by name with no id.
func (c *Client) listRealmsForAccess(ctx context.Context) ([]listedRealm, error) {
	status, body, err := c.accessGet(ctx, "/admin/realms")
	if err != nil {
		return nil, fmt.Errorf("failed to list realms: %w", err)
	}
	if status == http.StatusForbidden {
		return nil, errAccessRefused
	}
	if status == http.StatusUnauthorized {
		return nil, errTokenRejected
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("failed to list realms, status: %d", status)
	}
	var reps []struct {
		ID    string `json:"id"`
		Realm string `json:"realm"`
	}
	if err := json.Unmarshal(body, &reps); err != nil {
		return nil, fmt.Errorf("failed to parse realms: %w", err)
	}
	realms := make([]listedRealm, 0, len(reps))
	for _, rep := range reps {
		if rep.Realm == "" {
			continue
		}
		realms = append(realms, listedRealm{name: rep.Realm, readable: rep.ID != ""})
	}
	return realms, nil
}

// roleResult is what one call says about one role.
type roleResult int

const (
	roleHeld roleResult = iota
	roleMissing
	roleUnknown
)

// checkRealmAccess checks the roles in one realm. A realm name that is not a
// valid path segment leaves every role but view-realm unchecked.
func (c *Client) checkRealmAccess(ctx context.Context, realm listedRealm) RealmAccess {
	access := RealmAccess{Realm: realm.name, MissingRoles: []string{}}
	if !realm.readable {
		access.MissingRoles = append(access.MissingRoles, RoleViewRealm)
	}

	seg, segErr := pathSegment(realm.name)
	checks := []struct {
		role  string
		check func(base string) roleResult
	}{
		{RoleViewUsers, func(base string) roleResult { return c.checkUsersAccess(ctx, base, realm.name) }},
		{RoleViewClients, func(base string) roleResult { return c.checkListAccess(ctx, base+"/clients?first=0&max=1", true) }},
		{RoleViewEvents, func(base string) roleResult { return c.checkListAccess(ctx, base+"/events?first=0&max=1", false) }},
		{RoleViewIdentityProviders, func(base string) roleResult {
			return c.checkListAccess(ctx, base+"/identity-provider/instances?first=0&max=1", false)
		}},
	}
	for _, chk := range checks {
		result := roleUnknown
		if segErr == nil && ctx.Err() == nil {
			result = chk.check("/admin/realms/" + seg)
		}
		switch result {
		case roleMissing:
			access.MissingRoles = append(access.MissingRoles, chk.role)
		case roleUnknown:
			access.UncheckedRoles = append(access.UncheckedRoles, chk.role)
		}
	}
	return access
}

// checkUsersAccess counts the users, then lists one. query-users alone counts
// but lists none, so a realm with users and an empty list lacks view-users. A
// realm that counts no users is settled from the token.
func (c *Client) checkUsersAccess(ctx context.Context, base, realm string) roleResult {
	status, body, err := c.accessGet(ctx, base+"/users/count")
	if result, done := refusalResult(status, err); done {
		return result
	}
	count, err := strconv.Atoi(string(bytes.TrimSpace(body)))
	if err != nil {
		return roleUnknown
	}
	if count == 0 {
		return c.usersRoleFromToken(ctx, realm)
	}
	return c.checkListAccess(ctx, base+"/users?first=0&max=1&briefRepresentation=true", true)
}

// usersRoleFromToken settles a realm that counts no users. Keycloak 25 and
// earlier count 0 for a client with query-users alone, so the calls cannot
// tell an empty realm from a missing view-users; the roles in the client's
// access token, which the Admin API authorizes from, can. A token without
// roles for the realm's management client says nothing, so the role is then
// taken as held.
func (c *Client) usersRoleFromToken(ctx context.Context, realm string) roleResult {
	token, err := c.getAccessToken(ctx)
	if err != nil {
		return roleHeld
	}
	roles, ok := tokenClientRoles(token)[c.managementClientID(realm)]
	if !ok {
		return roleHeld
	}
	for _, role := range roles {
		if role == RoleViewUsers || role == "manage-users" {
			return roleHeld
		}
	}
	return roleMissing
}

// managementClientID names the client that holds a realm's admin roles for
// this client: <realm>-realm in master, realm-management in the realm itself.
func (c *Client) managementClientID(realm string) string {
	if c.config.AdminRealm == "" || c.config.AdminRealm == "master" {
		return realm + "-realm"
	}
	return "realm-management"
}

// tokenClientRoles reads the client roles an access token carries, by client.
// It only decodes the payload: the token is this client's own, just issued.
func tokenClientRoles(token string) map[string][]string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var claims struct {
		ResourceAccess map[string]struct {
			Roles []string `json:"roles"`
		} `json:"resource_access"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil
	}
	out := make(map[string][]string, len(claims.ResourceAccess))
	for client, access := range claims.ResourceAccess {
		out[client] = access.Roles
	}
	return out
}

// checkListAccess asks for a list. A refusal means the role is missing; with
// emptyMeansMissing, so does an empty list, for lists Keycloak answers empty
// to a client that only holds the matching query role.
func (c *Client) checkListAccess(ctx context.Context, path string, emptyMeansMissing bool) roleResult {
	status, body, err := c.accessGet(ctx, path)
	if result, done := refusalResult(status, err); done {
		return result
	}
	var items []json.RawMessage
	if err := json.Unmarshal(body, &items); err != nil {
		return roleUnknown
	}
	if emptyMeansMissing && len(items) == 0 {
		return roleMissing
	}
	return roleHeld
}

// refusalResult settles a call that failed or was not answered with 200.
func refusalResult(status int, err error) (roleResult, bool) {
	switch {
	case err != nil:
		return roleUnknown, true
	case status == http.StatusForbidden:
		return roleMissing, true
	case status != http.StatusOK:
		return roleUnknown, true
	}
	return roleHeld, false
}

// accessGet makes one GET and returns its status and a bounded body.
func (c *Client) accessGet(ctx context.Context, path string) (int, []byte, error) {
	resp, err := c.get(ctx, path)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAccessReplyBytes))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}
