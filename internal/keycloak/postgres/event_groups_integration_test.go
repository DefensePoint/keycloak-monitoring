// Grouped counts of stored events, checked against known rows.
//
// Requires a real PostgreSQL instance via KMT_TEST_DATABASE_DSN; skipped when
// unset.
package postgres

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
	"github.com/DefensePoint/keycloak-monitoring/pkg/database"
)

// groupEvent is one stored event as the grouped count sees it.
type groupEvent struct {
	Type, Error, Client, IP, User, UserID string
}

type eventGroupsFixture struct {
	t      *testing.T
	db     *gorm.DB
	repo   *EventRepository
	tenant string
	base   time.Time
	n      int
}

func newEventGroupsFixture(t *testing.T) *eventGroupsFixture {
	t.Helper()
	db := newEventStatsDB(t)
	f := &eventGroupsFixture{
		t:      t,
		db:     db,
		repo:   NewEventRepository(db),
		tenant: fmt.Sprintf("event-groups-%d", time.Now().UnixNano()),
		base:   time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Second),
	}
	t.Cleanup(func() {
		db.Where("tenant_id IN ?", []string{f.tenant, f.tenant + "-other"}).Delete(&database.KeycloakEvent{})
	})
	return f
}

// seed stores n copies of e in the fixture tenant's realm "prod", a
// millisecond apart from base.
func (f *eventGroupsFixture) seed(n int, e groupEvent) {
	f.t.Helper()
	f.seedIn(f.tenant, "prod", f.base, n, e)
}

func (f *eventGroupsFixture) seedIn(tenant, realm string, at time.Time, n int, e groupEvent) {
	f.t.Helper()
	rows := make([]*database.KeycloakEvent, 0, n)
	for i := 0; i < n; i++ {
		f.n++
		rows = append(rows, &database.KeycloakEvent{
			TenantID:   tenant,
			Time:       at.Add(time.Duration(f.n) * time.Millisecond),
			EventID:    fmt.Sprintf("%s-%d", tenant, f.n),
			RealmID:    realm,
			RealmName:  realm,
			EventType:  e.Type,
			EventError: e.Error,
			ClientID:   e.Client,
			IPAddress:  e.IP,
			Username:   e.User,
			UserID:     e.UserID,
		})
	}
	if err := f.db.CreateInBatches(rows, 1000).Error; err != nil {
		f.t.Fatalf("seed: %v", err)
	}
}

// query fills in the tenant, realm and a window around the seeded rows.
func (f *eventGroupsFixture) query(q keycloak.EventGroupQuery) []keycloak.EventGroup {
	f.t.Helper()
	q.TenantID, q.Realm = f.tenant, "prod"
	if q.From.IsZero() {
		q.From, q.To = f.base.Add(-time.Minute), f.base.Add(10*time.Minute)
	}
	if q.Min == 0 {
		q.Min = 1
	}
	got, err := f.repo.CountEventGroups(context.Background(), q)
	if err != nil {
		f.t.Fatalf("CountEventGroups: %v", err)
	}
	return got
}

func wantGroups(t *testing.T, got []keycloak.EventGroup, want ...keycloak.EventGroup) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %+v\nwant     %+v", got, want)
	}
}

func TestCountEventGroups_PerRealm(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(12, groupEvent{Type: "LOGIN_ERROR"})
	f.seed(5, groupEvent{Type: "LOGIN"})

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, Min: 11}),
		keycloak.EventGroup{Count: 12})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, Min: 12}),
		keycloak.EventGroup{Count: 12})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, Min: 13}))
	// Several types count together.
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR", "LOGIN"}}),
		keycloak.EventGroup{Count: 17})
}

func TestCountEventGroups_ErrorIncludeExclude(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(3, groupEvent{Type: "LOGIN_ERROR", Error: "user_not_found"})
	f.seed(4, groupEvent{Type: "LOGIN_ERROR", Error: "invalid_user_credentials"})
	f.seed(2, groupEvent{Type: "LOGIN_ERROR", Error: "cookie_not_found"})
	f.seed(1, groupEvent{Type: "LOGIN_ERROR"})
	types := []string{"LOGIN_ERROR"}

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, Errors: []string{"user_not_found"}}),
		keycloak.EventGroup{Count: 3})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, Errors: []string{"user_not_found", "invalid_user_credentials"}}),
		keycloak.EventGroup{Count: 7})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, Errors: []string{"*_not_found"}}),
		keycloak.EventGroup{Count: 5})
	// An event with no error is not excluded by error_not.
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, ErrorsNot: []string{"cookie_not_found"}}),
		keycloak.EventGroup{Count: 8})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, ErrorsNot: []string{"*_not_found"}}),
		keycloak.EventGroup{Count: 5})
}

func TestCountEventGroups_WildcardType(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(2, groupEvent{Type: "IDENTITY_PROVIDER_LOGIN_ERROR"})
	f.seed(3, groupEvent{Type: "IDENTITY_PROVIDER_POST_LOGIN_ERROR"})
	f.seed(4, groupEvent{Type: "LOGIN_ERROR"})
	// Only * is a wildcard: _ and % in a pattern are literal.
	f.seed(5, groupEvent{Type: "LOGINXERROR"})
	f.seed(6, groupEvent{Type: "A%B"})
	f.seed(7, groupEvent{Type: "AxxB"})

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"IDENTITY_PROVIDER_*_ERROR"}}),
		keycloak.EventGroup{Count: 5})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERR*"}}),
		keycloak.EventGroup{Count: 4})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"A%B"}}),
		keycloak.EventGroup{Count: 6})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"A%*"}}),
		keycloak.EventGroup{Count: 6})
}

func TestCountEventGroups_ByClientIPUser(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(3, groupEvent{Type: "LOGIN_ERROR", Client: "app-a", IP: "10.0.0.1", User: "alice"})
	f.seed(2, groupEvent{Type: "LOGIN_ERROR", Client: "app-b", IP: "10.0.0.2", User: "bob"})
	f.seed(2, groupEvent{Type: "LOGIN_ERROR", Client: "app-c", IP: "10.0.0.3", User: "carol"})
	// No client, IP or user: left out of a count grouped by that field.
	f.seed(4, groupEvent{Type: "LOGIN_ERROR"})
	types := []string{"LOGIN_ERROR"}

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"client"}}),
		keycloak.EventGroup{Client: "app-a", Count: 3},
		keycloak.EventGroup{Client: "app-b", Count: 2},
		keycloak.EventGroup{Client: "app-c", Count: 2})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"ip"}}),
		keycloak.EventGroup{IP: "10.0.0.1", Count: 3},
		keycloak.EventGroup{IP: "10.0.0.2", Count: 2},
		keycloak.EventGroup{IP: "10.0.0.3", Count: 2})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"user"}}),
		keycloak.EventGroup{User: "alice", Count: 3},
		keycloak.EventGroup{User: "bob", Count: 2},
		keycloak.EventGroup{User: "carol", Count: 2})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"client", "ip"}, Min: 3}),
		keycloak.EventGroup{Client: "app-a", IP: "10.0.0.1", Count: 3})
	// Ungrouped, every event counts.
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types}), keycloak.EventGroup{Count: 11})
}

func TestCountEventGroups_UserGroupIsCaseInsensitive(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(2, groupEvent{Type: "LOGIN_ERROR", User: "Bob"})
	f.seed(3, groupEvent{Type: "LOGIN_ERROR", User: "bob"})

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, GroupBy: []string{"user"}}),
		keycloak.EventGroup{User: "bob", Count: 5})
}

func TestCountEventGroups_DistinctCounts(t *testing.T) {
	f := newEventGroupsFixture(t)
	// alice: 9 events from 4 addresses. bob: 3 events from 1.
	for i, n := range []int{3, 3, 2, 1} {
		f.seed(n, groupEvent{Type: "LOGIN_ERROR", User: "alice", IP: fmt.Sprintf("10.0.0.%d", i+1)})
	}
	f.seed(3, groupEvent{Type: "LOGIN_ERROR", User: "bob", IP: "10.0.0.1"})
	// An event with no address adds no address.
	f.seed(1, groupEvent{Type: "LOGIN_ERROR", User: "bob"})
	types := []string{"LOGIN_ERROR"}

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"user"}, Count: "distinct_ips"}),
		keycloak.EventGroup{User: "alice", Count: 4},
		keycloak.EventGroup{User: "bob", Count: 1})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"user"}, Count: "distinct_ips", Min: 4}),
		keycloak.EventGroup{User: "alice", Count: 4})
	// From 10.0.0.1 two users were tried, from the others one.
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, GroupBy: []string{"ip"}, Count: "distinct_users", Min: 2}),
		keycloak.EventGroup{IP: "10.0.0.1", Count: 2})
	// Realm-wide: four addresses, two users.
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, Count: "distinct_ips"}), keycloak.EventGroup{Count: 4})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: types, Count: "distinct_users"}), keycloak.EventGroup{Count: 2})
}

func TestCountEventGroups_UserExists(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(3, groupEvent{Type: "LOGIN_ERROR", User: "alice", UserID: "id-alice", IP: "10.0.0.1"})
	f.seed(4, groupEvent{Type: "LOGIN_ERROR", User: "ghost", IP: "10.0.0.1"})

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, GroupBy: []string{"ip"}, UserExists: true}),
		keycloak.EventGroup{IP: "10.0.0.1", Count: 3})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, GroupBy: []string{"ip"}}),
		keycloak.EventGroup{IP: "10.0.0.1", Count: 7})
}

func TestCountEventGroups_UnknownClientsFold(t *testing.T) {
	f := newEventGroupsFixture(t)
	for _, made := range []string{"made-up-1", "made-up-2", "made-up-3"} {
		f.seed(1, groupEvent{Type: "CLIENT_LOGIN_ERROR", Error: "client_not_found", Client: made})
	}
	f.seed(1, groupEvent{Type: "CLIENT_LOGIN_ERROR", Error: "client_not_found"})
	f.seed(2, groupEvent{Type: "CLIENT_LOGIN_ERROR", Error: "invalid_client_credentials", Client: "real-app"})

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"CLIENT_LOGIN_ERROR"}, GroupBy: []string{"client"}}),
		keycloak.EventGroup{Client: keycloak.UnknownClientGroup, Count: 4},
		keycloak.EventGroup{Client: "real-app", Count: 2})
}

func TestCountEventGroups_ClientFilter_WindowAndTenantScope(t *testing.T) {
	f := newEventGroupsFixture(t)
	f.seed(3, groupEvent{Type: "LOGIN_ERROR", Client: "security-admin-console"})
	f.seed(4, groupEvent{Type: "LOGIN_ERROR", Client: "account"})
	// Noise: another tenant, another realm, and outside the window.
	f.seedIn(f.tenant+"-other", "prod", f.base, 5, groupEvent{Type: "LOGIN_ERROR", Client: "security-admin-console"})
	f.seedIn(f.tenant, "staging", f.base, 6, groupEvent{Type: "LOGIN_ERROR", Client: "security-admin-console"})
	f.seedIn(f.tenant, "prod", f.base.Add(-2*time.Hour), 7, groupEvent{Type: "LOGIN_ERROR", Client: "security-admin-console"})

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, ClientIDs: []string{"security-admin-console"}}),
		keycloak.EventGroup{Count: 3})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, ClientIDs: []string{"security-admin-console", "account"}}),
		keycloak.EventGroup{Count: 7})
	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}}), keycloak.EventGroup{Count: 7})
}

func TestCountEventGroups_Limit(t *testing.T) {
	f := newEventGroupsFixture(t)
	for i, n := range []int{1, 5, 3, 2, 4} {
		f.seed(n, groupEvent{Type: "LOGIN_ERROR", Client: fmt.Sprintf("app-%d", i)})
	}

	wantGroups(t, f.query(keycloak.EventGroupQuery{EventTypes: []string{"LOGIN_ERROR"}, GroupBy: []string{"client"}, Limit: 3}),
		keycloak.EventGroup{Client: "app-1", Count: 5},
		keycloak.EventGroup{Client: "app-4", Count: 4},
		keycloak.EventGroup{Client: "app-2", Count: 3})
}

func TestCountEventGroups_RejectsWhatItCannotCount(t *testing.T) {
	f := newEventGroupsFixture(t)
	ctx := context.Background()
	base := keycloak.EventGroupQuery{TenantID: f.tenant, Realm: "prod", From: f.base, To: f.base.Add(time.Minute)}

	noTypes := base
	if _, err := f.repo.CountEventGroups(ctx, noTypes); err == nil {
		t.Error("no event types: want an error, a count of every event is never meant")
	}
	badGroup := base
	badGroup.EventTypes, badGroup.GroupBy = []string{"LOGIN_ERROR"}, []string{"host"}
	if _, err := f.repo.CountEventGroups(ctx, badGroup); err == nil {
		t.Error("unknown group_by: want an error")
	}
	badCount := base
	badCount.EventTypes, badCount.Count = []string{"LOGIN_ERROR"}, "sum"
	if _, err := f.repo.CountEventGroups(ctx, badCount); err == nil {
		t.Error("unknown count: want an error")
	}
}

// The heaviest shape, distinct addresses per user over an hour of a busy
// realm, on a realistic number of rows.
func TestCountEventGroups_Speed(t *testing.T) {
	f := newEventGroupsFixture(t)
	const users, perUser = 500, 100
	rows := make([]*database.KeycloakEvent, 0, users*perUser)
	for u := 0; u < users; u++ {
		for i := 0; i < perUser; i++ {
			n := u*perUser + i
			rows = append(rows, &database.KeycloakEvent{
				TenantID:   f.tenant,
				Time:       f.base.Add(time.Duration(n) * time.Millisecond),
				EventID:    fmt.Sprintf("%s-speed-%d", f.tenant, n),
				RealmID:    "prod",
				RealmName:  "prod",
				EventType:  "LOGIN_ERROR",
				EventError: "invalid_user_credentials",
				ClientID:   "app",
				IPAddress:  fmt.Sprintf("10.%d.%d.%d", u%4, i%7, u%250),
				Username:   fmt.Sprintf("user-%d", u),
			})
		}
	}
	if err := f.db.CreateInBatches(rows, 2000).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	start := time.Now()
	got := f.query(keycloak.EventGroupQuery{
		EventTypes: []string{"LOGIN_ERROR"}, GroupBy: []string{"user"}, Count: "distinct_ips", Min: 4, Limit: 1000,
	})
	took := time.Since(start)
	t.Logf("distinct addresses per user over %d rows: %d groups in %s", len(rows), len(got), took)
	if len(got) != users {
		t.Errorf("groups = %d, want %d (each user used 7 addresses)", len(got), users)
	}
	if took > 2*time.Second {
		t.Errorf("query took %s, want under 2s", took)
	}
}
