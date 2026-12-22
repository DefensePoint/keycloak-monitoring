package keycloak

import (
	"context"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/pkg/keycloakadmin"
)

// Keycloak saves an SSO login's IDENTITY_PROVIDER_POST_LOGIN event without a
// user. The Adaptive MFA plugin stamps the user it scored on the event as
// amfa_user_id, and that event is the one that carries the login's risk
// level, so the Events page showed a risk level with nobody to attach it to.
func TestCollectEvents_UserOfAnEventKeycloakSavedWithoutOne(t *testing.T) {
	const federated = "f:11111111-2222-4333-8444-555555555555:testuser"

	client := newMockAdminAPI()
	eventRepo := newMockEventRepository()
	generalEventRepo := newMockGeneralEventRepository()

	stamped := time.Now().UnixMilli()
	client.EventsFunc = func(ctx context.Context, realmName string) ([]*keycloakadmin.EventRepresentation, error) {
		return []*keycloakadmin.EventRepresentation{
			{
				// An SSO login AMFA scored: no user, but the scored user in the details.
				ID: "evt-scored", Time: stamped, Type: "IDENTITY_PROVIDER_POST_LOGIN", RealmID: "realm-1", ClientID: "test-client",
				Details: map[string]string{"amfa_user_id": federated, "risk_level": "2"},
			},
			{
				// Keycloak's own user wins over the detail.
				ID: "evt-own-user", Time: stamped, Type: "LOGIN", RealmID: "realm-1", ClientID: "test-client", UserID: "user-1",
				Details: map[string]string{"amfa_user_id": "someone-else"},
			},
			{
				// Neither: the event stays without a user.
				ID: "evt-no-user", Time: stamped, Type: "IDENTITY_PROVIDER_POST_LOGIN", RealmID: "realm-1", ClientID: "test-client",
				Details: map[string]string{},
			},
		}, nil
	}

	monitor := NewMonitor("tenant-1", "Test Tenant", client, newTestConfig(), newTestLogger(),
		eventRepo, generalEventRepo, newMockMetricsRepository(), newMockHealthRepository(),
		newMockRealmRepository(), newMockEventAlertConverter(), newMockHealthAlertManager())
	monitor.collectEvents(context.Background())

	shown := map[string]string{}
	for _, e := range generalEventRepo.getSavedEvents() {
		shown[e.EventID] = e.UserID
	}
	want := map[string]string{"evt-scored": federated, "evt-own-user": "user-1", "evt-no-user": ""}
	if len(shown) != len(want) {
		t.Fatalf("events shown = %v, want %v", shown, want)
	}
	for id, user := range want {
		if shown[id] != user {
			t.Errorf("event %s is shown with user %q, want %q", id, shown[id], user)
		}
	}

	// keycloak_events is Keycloak's own record, and the threshold rules count
	// it by user and by whether an event has one. It keeps what Keycloak sent.
	stored := map[string]string{}
	for _, e := range eventRepo.getSavedEvents() {
		stored[e.EventID] = e.UserID
	}
	if got := stored["evt-scored"]; got != "" {
		t.Errorf("stored Keycloak event has user %q, want it left as Keycloak sent it", got)
	}
	if got := stored["evt-own-user"]; got != "user-1" {
		t.Errorf("stored Keycloak event has user %q, want user-1", got)
	}
}
