package chi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/DefensePoint/keycloak-monitoring/pkg/keycloakadmin"
)

// Test connection sends a request to a server the caller names. Its errors can
// describe that server's reply, such as the body of a failed token request, so
// echoing them would hand the caller whatever the server returned. They belong
// in the log only.

// upstreamReply stands in for content a target server returned.
const upstreamReply = "UPSTREAM-REPLY-must-not-reach-the-caller"

type clientCreationFailure struct{}

func (clientCreationFailure) Error() string {
	return "authentication failed with status 400: " + upstreamReply
}
func (clientCreationFailure) IsClientCreationError() bool { return true }

type failingConnectionTester struct{ err error }

func (t failingConnectionTester) TestConnection(context.Context, string, string, string, string) (*keycloakadmin.AccessReport, error) {
	return nil, t.err
}
func (t failingConnectionTester) ValidateServerURL(context.Context, string) error { return nil }

func TestTestConnection_DoesNotReturnTheTargetsReply(t *testing.T) {
	h := NewTenantHandlers(nil, nil, failingConnectionTester{err: clientCreationFailure{}}, newTestLogger(), nil, nil)

	body := `{"server_url":"https://keycloak.example.com","client_id":"monitoring-service","client_secret":"s"}`
	req := httptest.NewRequest(http.MethodPost, "/api/tenants/test-connection", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.testConnection(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if strings.Contains(rec.Body.String(), upstreamReply) {
		t.Errorf("response carries the target server's reply: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Failed to create Keycloak client") {
		t.Errorf("response = %s, want the generic failure message", rec.Body.String())
	}
}

// reportingConnectionTester connects and returns the given access report; a
// nil report means the roles could not be checked.
type reportingConnectionTester struct{ report *keycloakadmin.AccessReport }

func (t reportingConnectionTester) TestConnection(context.Context, string, string, string, string) (*keycloakadmin.AccessReport, error) {
	return t.report, nil
}
func (t reportingConnectionTester) ValidateServerURL(context.Context, string) error { return nil }

type testConnectionReply struct {
	Status  string                      `json:"status"`
	Message string                      `json:"message"`
	Access  *keycloakadmin.AccessReport `json:"access"`
}

func runTestConnection(t *testing.T, report *keycloakadmin.AccessReport) testConnectionReply {
	t.Helper()
	h := NewTenantHandlers(nil, nil, reportingConnectionTester{report: report}, newTestLogger(), nil, nil)
	body := `{"server_url":"https://keycloak.example.com","client_id":"monitoring-service","client_secret":"s"}`
	req := httptest.NewRequest(http.MethodPost, "/api/tenants/test-connection", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.testConnection(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	var reply testConnectionReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatalf("reply %s: %v", rec.Body.String(), err)
	}
	return reply
}

func TestTestConnection_AllRolesIsASuccess(t *testing.T) {
	report := &keycloakadmin.AccessReport{CanListRealms: true, Realms: []keycloakadmin.RealmAccess{
		{Realm: "demo", MissingRoles: []string{}},
		{Realm: "master", MissingRoles: []string{}},
	}}

	reply := runTestConnection(t, report)

	if reply.Status != "success" {
		t.Errorf("status = %q, want success", reply.Status)
	}
	if !strings.Contains(reply.Message, "demo, master") {
		t.Errorf("message = %q, want the realms it can read", reply.Message)
	}
	if !reflect.DeepEqual(reply.Access, report) {
		t.Errorf("access = %+v, want %+v", reply.Access, report)
	}
}

func TestTestConnection_MissingRolesIsAWarningNamingThem(t *testing.T) {
	report := &keycloakadmin.AccessReport{CanListRealms: true, Realms: []keycloakadmin.RealmAccess{
		{Realm: "demo", MissingRoles: []string{"view-users", "view-events"}},
		{Realm: "master", MissingRoles: []string{}},
	}}

	reply := runTestConnection(t, report)

	if reply.Status != "warning" {
		t.Errorf("status = %q, want warning", reply.Status)
	}
	if !strings.Contains(reply.Message, "demo (view-users, view-events)") || strings.Contains(reply.Message, "master (") {
		t.Errorf("message = %q, want demo's missing roles only", reply.Message)
	}
	if !reflect.DeepEqual(reply.Access, report) {
		t.Errorf("access = %+v, want %+v", reply.Access, report)
	}
}

// A client without any admin role gets a token, so the test used to pass it.
func TestTestConnection_NoAdminRolesIsAWarning(t *testing.T) {
	reply := runTestConnection(t, &keycloakadmin.AccessReport{CanListRealms: false, Realms: []keycloakadmin.RealmAccess{}})

	if reply.Status != "warning" {
		t.Errorf("status = %q, want warning", reply.Status)
	}
	// Keycloak 25 and earlier also refuse it to a client whose roles are left
	// out of a lightweight access token, so both causes are named.
	if !strings.Contains(reply.Message, "cannot list any realm") || !strings.Contains(reply.Message, "access token does not carry them") {
		t.Errorf("message = %q, want that it cannot list realms, and both causes", reply.Message)
	}
}

// Red Hat build of Keycloak 26.6.9 and later reject a token without the
// kc-admin-api scope, so nothing is monitored whatever roles the client holds.
func TestTestConnection_RejectedTokenNamesTheAdminAPIScope(t *testing.T) {
	report := &keycloakadmin.AccessReport{CanListRealms: false, TokenRejected: true, Realms: []keycloakadmin.RealmAccess{}}

	reply := runTestConnection(t, report)

	if reply.Status != "warning" {
		t.Errorf("status = %q, want warning", reply.Status)
	}
	if !strings.Contains(reply.Message, "rejected the client's token") || !strings.Contains(reply.Message, "kc-admin-api") ||
		strings.Contains(reply.Message, "no admin roles") {
		t.Errorf("message = %q, want the rejected token and the kc-admin-api scope", reply.Message)
	}
	if !reflect.DeepEqual(reply.Access, report) {
		t.Errorf("access = %+v, want %+v", reply.Access, report)
	}
}

func TestTestConnection_UncheckedRolesAreAWarning(t *testing.T) {
	reply := runTestConnection(t, &keycloakadmin.AccessReport{CanListRealms: true, Realms: []keycloakadmin.RealmAccess{
		{Realm: "demo", MissingRoles: []string{}, UncheckedRoles: []string{"view-events"}},
	}})

	if reply.Status != "warning" {
		t.Errorf("status = %q, want warning", reply.Status)
	}
	if !strings.Contains(reply.Message, "could not check") || !strings.Contains(reply.Message, "demo (view-events)") {
		t.Errorf("message = %q, want the role that was not checked", reply.Message)
	}
}

func TestTestConnection_RolesThatCouldNotBeCheckedAreAWarning(t *testing.T) {
	reply := runTestConnection(t, nil)

	if reply.Status != "warning" {
		t.Errorf("status = %q, want warning", reply.Status)
	}
	if reply.Access != nil {
		t.Errorf("access = %+v, want none", reply.Access)
	}
	if !strings.Contains(reply.Message, "could not check") {
		t.Errorf("message = %q, want that the roles were not checked", reply.Message)
	}
}
