package fx

import (
	"context"
	"errors"
	"slices"
	"sort"
	"testing"

	"github.com/DefensePoint/keycloak-monitoring/internal/alerts"
	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/domain"

	"go.uber.org/fx/fxtest"
)

// staleStore holds open rule alerts and records which were resolved.
type staleStore struct {
	open     []*domain.Alert
	listErr  error
	prefix   string
	resolved []string
}

func (s *staleStore) ListOpenByCheckPrefix(_ context.Context, prefix string) ([]*domain.Alert, error) {
	s.prefix = prefix
	return s.open, s.listErr
}

func (s *staleStore) Resolve(_ context.Context, tenantID, alertID string) error {
	s.resolved = append(s.resolved, tenantID+"/"+alertID)
	return nil
}

func ruleAlert(id, tenantID, realm, ruleID string) *domain.Alert {
	return &domain.Alert{AlertID: id, TenantID: tenantID, RealmName: realm, CheckType: config.ThresholdRuleCheckPrefix + ruleID}
}

func staleGlobal(t *testing.T, checkerEnabled bool, rules ...config.ThresholdRuleConfig) config.KeycloakInstanceConfig {
	t.Helper()
	g := config.KeycloakInstanceConfig{ThresholdRules: normalizedRules(t, rules...)}
	g.EventChecker.Enabled = checkerEnabled
	return g
}

func resolveStale(t *testing.T, global config.KeycloakInstanceConfig, store *staleStore) []string {
	t.Helper()
	n := resolveStaleThresholdRuleAlerts(context.Background(), store, global, nil)
	if n != len(store.resolved) {
		t.Errorf("returned %d, resolved %d", n, len(store.resolved))
	}
	sort.Strings(store.resolved)
	return store.resolved
}

func TestStale_RemovedRuleResolved(t *testing.T) {
	store := &staleStore{open: []*domain.Alert{
		ruleAlert("a1", "t1", "acme", "kept"),
		ruleAlert("a2", "t1", "acme", "removed"),
	}}
	got := resolveStale(t, staleGlobal(t, true, rule("kept", "LOGIN_ERROR")), store)
	if !slices.Equal(got, []string{"t1/a2"}) {
		t.Errorf("resolved %v, want only the removed rule's alert", got)
	}
	if store.prefix != "threshold_rule:" {
		t.Errorf("listed by prefix %q", store.prefix)
	}
}

func TestStale_TenantOutOfScopeResolved(t *testing.T) {
	store := &staleStore{open: []*domain.Alert{
		ruleAlert("a1", "t1", "acme", "r"),
		ruleAlert("a2", "t2", "acme", "r"),
	}}
	scoped := rule("r", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Tenants = []string{"t1"} })
	if got := resolveStale(t, staleGlobal(t, true, scoped), store); !slices.Equal(got, []string{"t2/a2"}) {
		t.Errorf("resolved %v, want only tenant t2's alert", got)
	}
}

func TestStale_RealmOutOfScopeResolved(t *testing.T) {
	store := &staleStore{open: []*domain.Alert{
		ruleAlert("a1", "t1", "acme", "r"),
		ruleAlert("a2", "t1", "other", "r"),
	}}
	scoped := rule("r", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Realms = []string{"acme"} })
	if got := resolveStale(t, staleGlobal(t, true, scoped), store); !slices.Equal(got, []string{"t1/a2"}) {
		t.Errorf("resolved %v, want only realm other's alert", got)
	}
}

// With the event checker off no rule runs, so nothing would ever resolve
// what the rules left open.
func TestStale_CheckerDisabledResolvesAll(t *testing.T) {
	store := &staleStore{open: []*domain.Alert{
		ruleAlert("a1", "t1", "acme", "r"),
		ruleAlert("a2", "t2", "other", "r"),
	}}
	if got := resolveStale(t, staleGlobal(t, false, rule("r", "LOGIN_ERROR")), store); !slices.Equal(got, []string{"t1/a1", "t2/a2"}) {
		t.Errorf("resolved %v, want both", got)
	}
}

func TestStale_InScopeAlertKept(t *testing.T) {
	store := &staleStore{open: []*domain.Alert{ruleAlert("a1", "t1", "acme", "r")}}
	if got := resolveStale(t, staleGlobal(t, true, rule("r", "LOGIN_ERROR")), store); len(got) != 0 {
		t.Errorf("resolved %v, want nothing", got)
	}
}

func TestStale_ListErrorResolvesNothing(t *testing.T) {
	store := &staleStore{
		open:    []*domain.Alert{ruleAlert("a1", "t1", "acme", "removed")},
		listErr: errors.New("database unavailable"),
	}
	if got := resolveStale(t, staleGlobal(t, true), store); len(got) != 0 {
		t.Errorf("resolved %v after a failed list, want nothing", got)
	}
}

// staleRepo is an alerts repository of which only the sweep's two calls work.
type staleRepo struct {
	alerts.Repository
	*staleStore
}

func (r staleRepo) ListOpenByCheckPrefix(ctx context.Context, prefix string) ([]*domain.Alert, error) {
	return r.staleStore.ListOpenByCheckPrefix(ctx, prefix)
}

func (r staleRepo) Resolve(ctx context.Context, tenantID, alertID string) error {
	return r.staleStore.Resolve(ctx, tenantID, alertID)
}

// The sweep runs at startup even with the event checker off, which is when
// every rule alert is stale and no checker service exists to resolve one.
func TestStale_SweepRunsAtStartupWithTheCheckerOff(t *testing.T) {
	store := &staleStore{open: []*domain.Alert{ruleAlert("a1", "t1", "acme", "r")}}
	cfg := &config.AppConfig{}
	cfg.Keycloak.Global = staleGlobal(t, false, rule("r", "LOGIN_ERROR"))

	lc := fxtest.NewLifecycle(t)
	registerEventsCheckHooks(EventsCheckParams{Lifecycle: lc, Config: cfg, Alerts: staleRepo{staleStore: store}})
	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	if !slices.Equal(store.resolved, []string{"t1/a1"}) {
		t.Errorf("resolved %v at startup, want the rule's alert", store.resolved)
	}
}
