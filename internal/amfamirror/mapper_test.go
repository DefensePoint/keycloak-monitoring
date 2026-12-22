package amfamirror

import (
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/amfa"
	"github.com/DefensePoint/keycloak-monitoring/internal/events"
)

// The writer half of the source-string contract.
//
// The reader half is asserted by the tenant-scoping tests in
// internal/http/chi and reports, which pin the literal strings they expect to
// match. Nothing asserted what the writers actually stamp, so routing them
// through the shared helpers could have wired the wrong one (amfa where
// keycloak was meant) and the whole suite would still have passed.
func TestToDomainEvent_StampsTheAmfaSource(t *testing.T) {
	row := amfa.EventRow{
		EventID:   "e1",
		EventTime: time.Now().UTC(),
		EventType: "LOGIN",
	}
	ev := ToDomainEvent(row, "tenantA", "MyRealm", nil)

	if got, want := ev.Source, "amfa:MyRealm"; got != want {
		t.Errorf("Source = %q, want %q", got, want)
	}
	if got, want := ev.SourceSystem, "amfa"; got != want {
		t.Errorf("SourceSystem = %q, want %q", got, want)
	}
	// The tenant is the isolation boundary, so an unstamped row would be
	// invisible to every tenant-scoped query and un-purgeable.
	if got, want := ev.TenantID, "tenantA"; got != want {
		t.Errorf("TenantID = %q, want %q", got, want)
	}

	// And the value must be one a reader scoping to this realm will match,
	// which is the property that actually keeps tenant scoping working.
	var matched bool
	for _, s := range events.SourcesForRealm("MyRealm") {
		if s == ev.Source {
			matched = true
		}
	}
	if !matched {
		t.Errorf("Source %q is not in SourcesForRealm(%q) = %v; a tenant-scoped "+
			"query would silently exclude these rows",
			ev.Source, "MyRealm", events.SourcesForRealm("MyRealm"))
	}
}

// The reasons behind a login's risk level reach the platform only through the
// mirrored row, so the mapper is where they are kept or lost.
func TestToDomainEvent_CarriesTheRiskExplanation(t *testing.T) {
	risk := 3
	row := amfa.EventRow{
		EventID:   "e1",
		EventTime: time.Now().UTC(),
		EventType: "LOGIN",
		RiskLevel: &risk,
		RiskExplanation: &amfa.RiskExplanation{
			Mode:    "bayesian",
			Reasons: []string{"Signals pushing risk up: browser.", "Raising to Risk 3."},
		},
	}
	ev := ToDomainEvent(row, "tenantA", "MyRealm", nil)

	if ev.RiskExplanation == nil {
		t.Fatal("RiskExplanation is nil, want the AMFA row's explanation")
	}
	if got, want := ev.RiskExplanation.Mode, "bayesian"; got != want {
		t.Errorf("Mode = %q, want %q", got, want)
	}
	if got := ev.RiskExplanation.Reasons; len(got) != 2 || got[0] != "Signals pushing risk up: browser." || got[1] != "Raising to Risk 3." {
		t.Errorf("Reasons = %v, want the two AMFA reasons in order", got)
	}
	// The merge can replace the event's level with Keycloak's, so the reasons
	// carry the level they explain.
	if got := ev.RiskExplanation.RiskLevel; got == nil || *got != 3 {
		t.Errorf("RiskLevel = %v, want the AMFA row's 3", got)
	}
}

func TestToDomainEvent_NoRiskExplanationStaysNil(t *testing.T) {
	ev := ToDomainEvent(amfa.EventRow{EventID: "e1", EventType: "LOGIN"}, "tenantA", "MyRealm", nil)
	if ev.RiskExplanation != nil {
		t.Errorf("RiskExplanation = %+v, want nil when AMFA reported none", ev.RiskExplanation)
	}
}

// A Keycloak user ID is an opaque string. Users from a user storage
// federation provider have IDs of the form f:<component-id>:<username>, so
// the mirror must store whatever the engine reports, unchanged: the user's
// events are later looked up by this exact value.
func TestToDomainEvent_KeepsANonUUIDUserIDUnchanged(t *testing.T) {
	for _, id := range []string{
		"5d2ed022-0000-4000-8000-000000000001",
		"f:11111111-2222-4333-8444-555555555555:testuser",
		"f:AbCd-ef01_GhIjKlMnOpQr:Test.User@example.org",
		"f:11111111-2222-4333-8444-555555555555:name:with:colons",
	} {
		userID := id
		row := amfa.EventRow{
			EventID:   "e1",
			EventTime: time.Now().UTC(),
			EventType: "LOGIN",
			UserID:    &userID,
		}
		username := "testuser"
		ev := ToDomainEvent(row, "tenantA", "MyRealm", &amfa.KeycloakUser{Username: &username})

		if ev.UserID != id {
			t.Errorf("UserID = %q, want %q", ev.UserID, id)
		}
		if ev.Username != username {
			t.Errorf("Username = %q, want %q", ev.Username, username)
		}
	}
}
