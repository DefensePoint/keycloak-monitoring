// Whether a realm has events stored, which is how the monitor tells a realm's
// first collection from a return to it.
//
// Requires a real PostgreSQL instance via KMT_TEST_DATABASE_DSN; skipped when
// unset.
package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/pkg/database"
)

func TestHasRealmEvents(t *testing.T) {
	db := newEventStatsDB(t)
	repo := NewEventRepository(db)
	ctx := context.Background()

	tenant := fmt.Sprintf("has-realm-events-%d", time.Now().UnixNano())
	other := tenant + "-other"
	t.Cleanup(func() {
		db.Where("tenant_id IN ?", []string{tenant, other}).Delete(&database.KeycloakEvent{})
	})

	has := func(tenantID, realm string) bool {
		t.Helper()
		got, err := repo.HasRealmEvents(ctx, tenantID, realm)
		if err != nil {
			t.Fatalf("HasRealmEvents(%s, %s): %v", tenantID, realm, err)
		}
		return got
	}

	if has(tenant, "prod") {
		t.Fatal("a realm with nothing stored reports events")
	}

	// Another tenant's realm of the same name, and another realm of this
	// tenant, are not this realm's events.
	at := time.Now().UTC().Add(-time.Hour)
	seedEvent(t, db, other, "prod", "LOGIN", at, 1)
	seedEvent(t, db, tenant, "staging", "LOGIN", at, 1)
	if has(tenant, "prod") {
		t.Error("events of another tenant or realm count as this realm's")
	}

	seedEvent(t, db, tenant, "prod", "LOGIN_ERROR", at, 1)
	if !has(tenant, "prod") {
		t.Error("a realm with one stored event reports none")
	}
}
