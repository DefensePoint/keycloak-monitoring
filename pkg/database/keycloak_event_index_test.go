package database

import (
	"slices"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

// The event checks and the threshold rules count events of a tenant's realm
// by type inside a time window, once per realm and rule on every poll. The
// single-column indexes made that a scan of every event of the realm or of
// the type, whatever the window.
func TestKeycloakEvent_HasTheEventCountIndex(t *testing.T) {
	s, err := schema.Parse(&KeycloakEvent{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	found := false
	for _, idx := range s.ParseIndexes() {
		if idx.Name != "idx_keycloak_events_count" {
			continue
		}
		found = true
		for _, f := range idx.Fields {
			columns = append(columns, f.DBName)
		}
	}
	if !found {
		t.Fatal("KeycloakEvent has no index idx_keycloak_events_count")
	}
	if want := []string{"tenant_id", "realm_name", "event_type", "time"}; !slices.Equal(columns, want) {
		t.Errorf("index columns = %v, want %v", columns, want)
	}
}
