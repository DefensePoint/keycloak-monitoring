package keycloak

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/pkg/keycloakadmin"
)

// A realm collected for the first time brings a backfill of events that
// happened before anyone was watching. They are stored, but they are history:
// alerting on each of them is what flooded a channel on the first day.

type firstSyncFixture struct {
	m         *Monitor
	repo      *savedIDsEventRepo
	converter *mockEventAlertConverter
	streams   map[string]*fakeEventStream
	clock     time.Time
}

// newFirstSyncFixture builds a monitor over the given realms whose clock
// starts at start. stored says which realms already have events in the
// database; a nil error from the lookup unless lookupErr is set.
func newFirstSyncFixture(start time.Time, realms []string, stored map[string]bool, lookupErr error) *firstSyncFixture {
	f := &firstSyncFixture{
		repo:      newSavedIDsEventRepo(),
		converter: newMockEventAlertConverter(),
		streams:   map[string]*fakeEventStream{},
		clock:     start,
	}
	for _, realm := range realms {
		f.streams[realm] = &fakeEventStream{pageSize: 100}
	}
	f.repo.HasRealmEventsFunc = func(_ context.Context, _ string, realm string) (bool, error) {
		return stored[realm], lookupErr
	}
	client := newMockAdminAPI()
	client.GetEventsSinceFunc = func(ctx context.Context, realm string, since time.Time, first int) ([]*keycloakadmin.EventRepresentation, bool, error) {
		stream, ok := f.streams[realm]
		if !ok {
			return nil, false, nil
		}
		return stream.get(ctx, realm, since, first)
	}
	cfg := newTestConfig()
	cfg.Realms = realms
	f.m = NewMonitor("tenant-1", "Test Tenant", client, cfg, newTestLogger(),
		f.repo, newMockGeneralEventRepository(), newMockMetricsRepository(), newMockHealthRepository(), newMockRealmRepository(), f.converter, nil)
	f.m.now = func() time.Time { return f.clock }
	return f
}

func (f *firstSyncFixture) alerted() []string {
	var ids []string
	for _, e := range f.converter.getConvertedEvents() {
		ids = append(ids, e.EventID)
	}
	sort.Strings(ids)
	return ids
}

func sameIDs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestFirstSync_RealmWithoutStoredEvents_OldEventsDoNotAlert(t *testing.T) {
	start := time.Now().Truncate(time.Millisecond)
	f := newFirstSyncFixture(start, []string{"acme"}, map[string]bool{}, nil)
	f.streams["acme"].add(streamEvent("old", start.Add(-2*time.Minute)))

	f.m.collectEvents(context.Background())
	f.streams["acme"].add(streamEvent("new", start.Add(10*time.Second)))
	f.clock = start.Add(time.Minute)
	f.m.collectEvents(context.Background())

	if f.repo.count("old") != 1 || f.repo.count("new") != 1 {
		t.Errorf("saved old=%d new=%d, want each once: the backfill is still stored", f.repo.count("old"), f.repo.count("new"))
	}
	if got := f.alerted(); !sameIDs(got, "new") {
		t.Errorf("events handed to the event monitor = %v, want only [new]", got)
	}
}

// A restart, or downtime: the realm has events stored, so what happened while
// the monitor was away still alerts.
func TestFirstSync_RealmWithStoredEvents_OldEventsAlert(t *testing.T) {
	start := time.Now().Truncate(time.Millisecond)
	f := newFirstSyncFixture(start, []string{"acme"}, map[string]bool{"acme": true}, nil)
	f.streams["acme"].add(streamEvent("old", start.Add(-2*time.Minute)))

	f.m.collectEvents(context.Background())
	f.streams["acme"].add(streamEvent("new", start.Add(10*time.Second)))
	f.clock = start.Add(time.Minute)
	f.m.collectEvents(context.Background())

	if got := f.alerted(); !sameIDs(got, "new", "old") {
		t.Errorf("events handed to the event monitor = %v, want [new old]", got)
	}
}

// Not knowing whether the realm has events must not cost alerts.
func TestFirstSync_LookupError_BehavesAsBefore(t *testing.T) {
	start := time.Now().Truncate(time.Millisecond)
	f := newFirstSyncFixture(start, []string{"acme"}, map[string]bool{}, errors.New("database unavailable"))
	f.streams["acme"].add(streamEvent("old", start.Add(-2*time.Minute)))

	f.m.collectEvents(context.Background())
	f.streams["acme"].add(streamEvent("new", start.Add(10*time.Second)))
	f.clock = start.Add(time.Minute)
	f.m.collectEvents(context.Background())

	if got := f.alerted(); !sameIDs(got, "new", "old") {
		t.Errorf("events handed to the event monitor = %v, want [new old]", got)
	}
}

// A realm that starts being monitored on a tenant already running is a first
// sync too.
func TestFirstSync_RealmAddedLater_IsQuietToo(t *testing.T) {
	start := time.Now().Truncate(time.Millisecond)
	f := newFirstSyncFixture(start, []string{"acme"}, map[string]bool{"acme": true}, nil)
	f.m.collectEvents(context.Background())

	added := start.Add(10 * time.Minute)
	f.streams["later"] = &fakeEventStream{pageSize: 100}
	f.streams["later"].add(streamEvent("later-old", start.Add(5*time.Minute)))
	f.streams["acme"].add(streamEvent("acme-new", start.Add(9*time.Minute)))
	f.m.instanceConfig.Realms = []string{"acme", "later"}
	f.clock = added
	f.m.collectEvents(context.Background())

	f.streams["later"].add(streamEvent("later-new", added.Add(30*time.Second)))
	f.clock = added.Add(time.Minute)
	f.m.collectEvents(context.Background())

	if f.repo.count("later-old") != 1 {
		t.Errorf("later-old saved %d times, want once", f.repo.count("later-old"))
	}
	if got := f.alerted(); !sameIDs(got, "acme-new", "later-new") {
		t.Errorf("events handed to the event monitor = %v, want [acme-new later-new]", got)
	}
}
