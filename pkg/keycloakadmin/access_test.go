package keycloakadmin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// accessServer is a Keycloak that answers the admin API as Keycloak 26.6.3
// did for a service account holding the given realm-management roles in each
// realm (checked against a running Keycloak):
//   - a realm where the client holds no role is left out of the realm list,
//     and with no role anywhere the realm list itself is refused;
//   - without view-realm the realm is listed with no id;
//   - query-users alone counts users but lists none;
//   - query-clients alone lists no clients;
//   - any other call without its role is refused with 403.
//
// Keycloak 25 and earlier differ in one answer, set with countsNeedViewUsers:
// query-users alone counts 0 users, so the count says nothing about the role.
// The token is a JWT that carries the client's roles under resource_access, by
// <realm>-realm client, as for a client registered in master; lightweight
// leaves the roles out, as a lightweight access token does.
//
// fail maps a path suffix to a status to answer instead, for errors that are
// not about roles.
type accessServer struct {
	roles               map[string][]string
	users               map[string]int
	fail                map[string]int
	countsNeedViewUsers bool
	lightweight         bool
	// adminRealm registers the client in that realm instead of master, so its
	// roles come from realm-management.
	adminRealm string
}

func (s accessServer) token() string {
	claims := map[string]any{"sub": "service-account"}
	if !s.lightweight {
		access := map[string]any{}
		for realm, roles := range s.roles {
			if len(roles) > 0 {
				client := realm + "-realm"
				if s.adminRealm != "" {
					client = "realm-management"
				}
				access[client] = map[string]any{"roles": roles}
			}
		}
		claims["resource_access"] = access
	}
	payload, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc(payload) + ".sig"
}

func (s accessServer) has(realm, role string) bool {
	for _, r := range s.roles[realm] {
		if r == role {
			return true
		}
	}
	return false
}

func (s accessServer) client(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		for suffix, status := range s.fail {
			if strings.HasSuffix(p, suffix) {
				w.WriteHeader(status)
				return
			}
		}
		reply := func(ok bool, v any) {
			if !ok {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"unknown_error"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(v)
		}
		if strings.HasSuffix(p, "/protocol/openid-connect/token") {
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": s.token(), "expires_in": 300})
			return
		}
		if strings.HasSuffix(p, "/admin/serverinfo") {
			_ = json.NewEncoder(w).Encode(map[string]any{"systemInfo": map[string]any{"version": "26.6.3"}})
			return
		}
		if p == "/admin/realms" {
			realms := []map[string]string{}
			for realm, roles := range s.roles {
				if len(roles) == 0 {
					continue
				}
				rep := map[string]string{"realm": realm}
				if s.has(realm, "view-realm") {
					rep["id"] = "id-" + realm
				}
				realms = append(realms, rep)
			}
			reply(len(realms) > 0, realms)
			return
		}
		parts := strings.Split(strings.TrimPrefix(p, "/admin/realms/"), "/")
		realm, rest := parts[0], strings.Join(parts[1:], "/")
		viewUsers := s.has(realm, "view-users")
		queryUsers := viewUsers || s.has(realm, "query-users")
		switch rest {
		case "users/count":
			count := s.users[realm]
			if s.countsNeedViewUsers && !viewUsers {
				count = 0
			}
			reply(queryUsers, count)
		case "users":
			users := []map[string]string{}
			if viewUsers && s.users[realm] > 0 {
				users = append(users, map[string]string{"id": "u1"})
			}
			reply(queryUsers, users)
		case "clients":
			clients := []map[string]string{}
			if s.has(realm, "view-clients") {
				clients = append(clients, map[string]string{"id": "c1", "clientId": "account"})
			}
			reply(s.has(realm, "view-clients") || s.has(realm, "query-clients"), clients)
		case "events":
			reply(s.has(realm, "view-events"), []map[string]string{})
		case "identity-provider/instances":
			reply(s.has(realm, "view-identity-providers"), []map[string]string{})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	adminRealm := "master"
	if s.adminRealm != "" {
		adminRealm = s.adminRealm
	}
	c, err := NewClient(context.Background(), &ClientConfig{
		ServerURL:    srv.URL,
		AdminRealm:   adminRealm,
		ClientID:     "monitoring-service",
		ClientSecret: "s",
		HTTPClient:   srv.Client(),
	}, noopLogger{})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	return c
}

func without(role string) []string {
	out := []string{}
	for _, r := range MonitoringRoles {
		if r != role {
			out = append(out, r)
		}
	}
	return out
}

func checkAccess(t *testing.T, s accessServer) *AccessReport {
	t.Helper()
	report, err := s.client(t).CheckMonitoringAccess(context.Background())
	if err != nil {
		t.Fatalf("CheckMonitoringAccess() error = %v", err)
	}
	return report
}

func TestCheckMonitoringAccess_AllRolesInEveryRealm(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"master": MonitoringRoles, "acme": MonitoringRoles},
		users: map[string]int{"master": 1, "acme": 3},
	})

	want := &AccessReport{CanListRealms: true, Realms: []RealmAccess{
		{Realm: "acme", MissingRoles: []string{}},
		{Realm: "master", MissingRoles: []string{}},
	}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v, want %+v", report, want)
	}
}

func TestCheckMonitoringAccess_NamesEachMissingRole(t *testing.T) {
	for _, role := range MonitoringRoles {
		t.Run(role, func(t *testing.T) {
			report := checkAccess(t, accessServer{
				roles: map[string][]string{"master": MonitoringRoles, "acme": without(role)},
				users: map[string]int{"master": 1, "acme": 3},
			})

			want := []RealmAccess{
				{Realm: "acme", MissingRoles: []string{role}},
				{Realm: "master", MissingRoles: []string{}},
			}
			if !reflect.DeepEqual(report.Realms, want) {
				t.Fatalf("got %+v, want %+v", report.Realms, want)
			}
		})
	}
}

// query-users counts users but lists none, so the Users panel and user
// details stay empty; it is no substitute for view-users.
func TestCheckMonitoringAccess_QueryUsersIsNotViewUsers(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"acme": append(without("view-users"), "query-users")},
		users: map[string]int{"acme": 3},
	})

	if got := report.Realms[0].MissingRoles; !reflect.DeepEqual(got, []string{"view-users"}) {
		t.Fatalf("missing roles = %v, want [view-users]", got)
	}
}

// A realm without users lists none whichever role the client has, so the
// client's token settles it: view-users there is not missing.
func TestCheckMonitoringAccess_RealmWithoutUsersIsNotAMissingRole(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"acme": MonitoringRoles},
		users: map[string]int{"acme": 0},
	})

	if got := report.Realms[0].MissingRoles; len(got) != 0 {
		t.Fatalf("missing roles = %v, want none", got)
	}
}

// Keycloak 25 and earlier count 0 users for a client with query-users alone,
// so an empty realm and a missing view-users look the same from the calls; the
// token shows the role is missing.
func TestCheckMonitoringAccess_QueryUsersIsNotViewUsersBeforeKeycloak26(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles:               map[string][]string{"acme": append(without("view-users"), "query-users")},
		users:               map[string]int{"acme": 3},
		countsNeedViewUsers: true,
	})

	if got := report.Realms[0].MissingRoles; !reflect.DeepEqual(got, []string{"view-users"}) {
		t.Fatalf("missing roles = %v, want [view-users]", got)
	}
}

// A client registered in the realm it monitors holds its roles from
// realm-management, so that is where the token is read.
func TestCheckMonitoringAccess_QueryUsersIsNotViewUsersForALocalClient(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles:               map[string][]string{"acme": append(without("view-users"), "query-users")},
		users:               map[string]int{"acme": 3},
		countsNeedViewUsers: true,
		adminRealm:          "acme",
	})

	if got := report.Realms[0].MissingRoles; !reflect.DeepEqual(got, []string{"view-users"}) {
		t.Fatalf("missing roles = %v, want [view-users]", got)
	}
}

// manage-users lets a client read users too, so it stands in for view-users.
func TestCheckMonitoringAccess_ManageUsersStandsInForViewUsers(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles:               map[string][]string{"acme": append(without("view-users"), "query-users", "manage-users")},
		users:               map[string]int{"acme": 0},
		countsNeedViewUsers: true,
	})

	if got := report.Realms[0].MissingRoles; len(got) != 0 {
		t.Fatalf("missing roles = %v, want none", got)
	}
}

// A token without role claims says nothing, so a realm counting no users is
// not taken as a missing view-users.
func TestCheckMonitoringAccess_TokenWithoutRolesLeavesViewUsersHeld(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles:       map[string][]string{"acme": append(without("view-users"), "query-users")},
		users:       map[string]int{"acme": 0},
		lightweight: true,
	})

	if got := report.Realms[0].MissingRoles; len(got) != 0 {
		t.Fatalf("missing roles = %v, want none", got)
	}
}

// query-clients lists no clients instead of refusing, and every realm has
// built-in clients, so an empty list means view-clients is missing.
func TestCheckMonitoringAccess_QueryClientsIsNotViewClients(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"acme": append(without("view-clients"), "query-clients")},
		users: map[string]int{"acme": 3},
	})

	if got := report.Realms[0].MissingRoles; !reflect.DeepEqual(got, []string{"view-clients"}) {
		t.Fatalf("missing roles = %v, want [view-clients]", got)
	}
}

func TestCheckMonitoringAccess_SeveralRolesMissingInRoleOrder(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"acme": {"view-users", "view-clients"}},
		users: map[string]int{"acme": 3},
	})

	want := []string{"view-realm", "view-events", "view-identity-providers"}
	if got := report.Realms[0].MissingRoles; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing roles = %v, want %v", got, want)
	}
}

// A client without any admin role gets a token, which is all the test checked
// before, but cannot even list the realms.
func TestCheckMonitoringAccess_NoRolesAtAll(t *testing.T) {
	report := checkAccess(t, accessServer{roles: map[string][]string{"master": {}, "acme": {}}})

	want := &AccessReport{CanListRealms: false, Realms: []RealmAccess{}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v, want %+v", report, want)
	}
}

// A realm where the client holds no role is not listed, so it cannot be named.
func TestCheckMonitoringAccess_RealmWithoutAnyRoleIsNotListed(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"master": MonitoringRoles, "acme": {}},
		users: map[string]int{"master": 1},
	})

	if len(report.Realms) != 1 || report.Realms[0].Realm != "master" {
		t.Fatalf("realms = %+v, want only master", report.Realms)
	}
}

// An answer that is not a refusal says nothing about the role, so the role is
// reported as not checked rather than missing.
func TestCheckMonitoringAccess_OtherErrorsLeaveTheRoleUnchecked(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"acme": MonitoringRoles},
		users: map[string]int{"acme": 3},
		fail:  map[string]int{"/acme/events": http.StatusNotFound},
	})

	got := report.Realms[0]
	if len(got.MissingRoles) != 0 || !reflect.DeepEqual(got.UncheckedRoles, []string{"view-events"}) {
		t.Fatalf("got %+v, want view-events unchecked and nothing missing", got)
	}
}

// A token without the kc-admin-api scope, which Red Hat build of Keycloak
// 26.6.9 and later require, is rejected with 401 on every Admin API call,
// whatever roles the client holds.
func TestCheckMonitoringAccess_RejectedTokenIsReported(t *testing.T) {
	report := checkAccess(t, accessServer{
		roles: map[string][]string{"acme": MonitoringRoles},
		fail:  map[string]int{"/admin/realms": http.StatusUnauthorized},
	})

	want := &AccessReport{CanListRealms: false, TokenRejected: true, Realms: []RealmAccess{}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v, want %+v", report, want)
	}
}

func TestCheckMonitoringAccess_FailedRealmListIsAnError(t *testing.T) {
	_, err := accessServer{
		roles: map[string][]string{"acme": MonitoringRoles},
		fail:  map[string]int{"/admin/realms": http.StatusNotFound},
	}.client(t).CheckMonitoringAccess(context.Background())

	if err == nil {
		t.Fatal("CheckMonitoringAccess() error = nil, want an error")
	}
}

// Once the context ends, the roles not yet checked are reported as such.
func TestCheckMonitoringAccess_EndedContextLeavesRolesUnchecked(t *testing.T) {
	c := accessServer{
		roles: map[string][]string{"acme": MonitoringRoles},
		users: map[string]int{"acme": 3},
	}.client(t)
	realms, err := c.listRealmsForAccess(context.Background())
	if err != nil {
		t.Fatalf("listRealmsForAccess() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	got := c.checkRealmAccess(ctx, realms[0])
	want := RealmAccess{Realm: "acme", MissingRoles: []string{}, UncheckedRoles: without("view-realm")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
