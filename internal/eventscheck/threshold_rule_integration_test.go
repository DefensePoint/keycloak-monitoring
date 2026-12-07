package eventscheck

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/alerts"
	alertspg "github.com/DefensePoint/keycloak-monitoring/internal/alerts/postgres"
	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/domain"
	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
	"github.com/DefensePoint/keycloak-monitoring/internal/logger"
	"github.com/DefensePoint/keycloak-monitoring/internal/testdb"
	"github.com/DefensePoint/keycloak-monitoring/pkg/database"
)

// A threshold rule through the real checker service and the real alerts
// repository: its alerts open, stay quiet while the condition holds, resolve
// when it clears and reopen when it returns, like the built-in checks'.

const ruleResolveAfter = 50 * time.Millisecond

type ruleFixture struct {
	repo     alerts.Repository
	counter  *groupsByRealm
	notifier *countingNotifier
	svc      Service
	tenantID string
	rule     config.ThresholdRuleConfig
}

func newRuleFixture(t *testing.T, rule config.ThresholdRuleConfig, silencer Silencer) *ruleFixture {
	t.Helper()
	dsn := testdb.DSN(t, "KMT_TEST_DATABASE_DSN")
	testdb.Lock(t, dsn)
	client, err := database.NewClient(testdb.DatabaseConfig(t, dsn), logger.NewNoop())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	f := &ruleFixture{
		repo:     alertspg.NewRepository(client.DB()),
		counter:  &groupsByRealm{groups: map[string][]keycloak.EventGroup{}},
		notifier: &countingNotifier{},
		tenantID: fmt.Sprintf("threshold-rule-%d", time.Now().UnixNano()),
		rule:     rule,
	}
	t.Cleanup(func() {
		client.DB().Unscoped().Where("tenant_id = ?", f.tenantID).Delete(&database.ConfigurationAlert{})
	})
	store := repoStore{f.repo}
	check := NewThresholdRuleCheck(rule, f.counter, store, silencer, discardLogger{}, f.tenantID, staticRealms("acme"), ruleResolveAfter)
	opts := []Option{WithResolveAfter(ruleResolveAfter)}
	if silencer != nil {
		opts = append(opts, WithSilencer(silencer))
	}
	f.svc = NewService([]Check{check}, store, f.notifier, discardLogger{}, time.Hour, opts...)
	return f
}

func (f *ruleFixture) poll(t *testing.T, groups ...keycloak.EventGroup) {
	t.Helper()
	f.counter.groups["acme"] = groups
	if err := f.svc.RunCheckNow(context.Background()); err != nil {
		t.Fatalf("RunCheckNow: %v", err)
	}
}

func (f *ruleFixture) open(t *testing.T) []*domain.Alert {
	t.Helper()
	list, err := f.repo.ListOpenByCheck(context.Background(), f.tenantID, f.rule.CheckType())
	if err != nil {
		t.Fatalf("ListOpenByCheck: %v", err)
	}
	return list
}

func TestThresholdRule_OpensResolvesAndReopensThroughService(t *testing.T) {
	f := newRuleFixture(t, testRule(nil), nil)
	over := keycloak.EventGroup{Count: 9}

	f.poll(t, over)
	open := f.open(t)
	if len(open) != 1 || open[0].Status != domain.AlertStatusActive || open[0].RealmName != "acme" {
		t.Fatalf("open alerts after the first detection = %+v, want one active alert", open)
	}
	if raised, _ := f.notifier.counts(); raised != 1 {
		t.Fatalf("notifications = %d, want 1", raised)
	}

	// Still over the threshold: the same alert, and no second notification.
	f.poll(t, over)
	if raised, _ := f.notifier.counts(); raised != 1 || len(f.open(t)) != 1 {
		t.Errorf("after a second detection: notifications = %d, open = %d, want 1 and 1", raised, len(f.open(t)))
	}

	// Cleared for longer than resolve_after: resolved, with a resolution notice.
	time.Sleep(2 * ruleResolveAfter)
	f.poll(t)
	if got := f.open(t); len(got) != 0 {
		t.Fatalf("open alerts after the condition cleared = %d, want 0", len(got))
	}
	if _, resolutions := f.notifier.counts(); resolutions != 1 {
		t.Errorf("resolution notices = %d, want 1", resolutions)
	}

	// Back over the threshold after staying clear: a new occurrence.
	time.Sleep(2 * ruleResolveAfter)
	f.poll(t, over)
	if raised, _ := f.notifier.counts(); raised != 2 || len(f.open(t)) != 1 {
		t.Errorf("after it recurred: notifications = %d, open = %d, want 2 and 1", raised, len(f.open(t)))
	}
}

// The cap through the database: the groups beyond it are one stored summary
// alert, which resolves once nothing overflows, and the capped alerts stay.
func TestThresholdRule_SummaryIsStoredAndResolves(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 2 })
	f := newRuleFixture(t, rule, nil)

	f.poll(t, clientGroups(9, 7, 5, 6)...)
	groups, summaries := split(f.open(t))
	if len(groups) != 2 || groups["app-9"] == nil || groups["app-7"] == nil {
		t.Fatalf("stored group alerts for %v, want app-9 and app-7", keysOf(groups))
	}
	if s := summaries["acme"]; s == nil || ruleMeta(s)["overflow_groups"] != "2" {
		t.Fatalf("stored summary = %+v, want one for 2 groups", s)
	}
	if raised, _ := f.notifier.counts(); raised != 3 {
		t.Errorf("notifications = %d, want 3: two groups and one summary, not one per group", raised)
	}

	// A third poll with the same four groups opens nothing new.
	f.poll(t, clientGroups(9, 7, 5, 6)...)
	if got := f.open(t); len(got) != 3 {
		t.Errorf("open alerts = %d, want 3", len(got))
	}

	// Two groups remain: the summary resolves, the group alerts stay open.
	time.Sleep(2 * ruleResolveAfter)
	f.poll(t, clientGroups(9, 7)...)
	groups, summaries = split(f.open(t))
	if len(groups) != 2 || len(summaries) != 0 {
		t.Errorf("open: groups %v, summaries %d, want app-9 and app-7 and no summary", keysOf(groups), len(summaries))
	}
}

// A rule on several event types has no single event type for a silence's
// alert_type to match; it is silenced by its rule id.
func TestThresholdRule_SilenceByRuleIDFieldMatch(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) {
		r.ID = "idp-errors"
		r.EventType = []string{"IDENTITY_PROVIDER_*_ERROR"}
	})
	sm := silencesFrom(t, config.AlertSilenceConfig{
		Matchers: config.AlertSilenceMatchersConfig{FieldMatches: map[string]string{"rule_id": "idp-errors"}},
	})
	f := newRuleFixture(t, rule, sm)

	f.poll(t, keycloak.EventGroup{Count: 9})
	if got := f.open(t); len(got) != 0 {
		t.Errorf("a silenced rule stored %d alerts, want none", len(got))
	}
	if raised, _ := f.notifier.counts(); raised != 0 {
		t.Errorf("a silenced rule notified %d times, want 0", raised)
	}
}

// A rule on one event type is silenced the way the built-in checks are: by
// alert_type naming that event type.
func TestThresholdRule_SilenceByAlertType(t *testing.T) {
	sm := silencesFrom(t, config.AlertSilenceConfig{
		Matchers: config.AlertSilenceMatchersConfig{AlertType: "LOGIN_ERROR"},
	})
	f := newRuleFixture(t, testRule(nil), sm)

	f.poll(t, keycloak.EventGroup{Count: 9})
	if got := f.open(t); len(got) != 0 {
		t.Errorf("a silenced rule stored %d alerts, want none", len(got))
	}
}
