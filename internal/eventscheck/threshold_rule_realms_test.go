package eventscheck

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
)

// warnLogger records warnings.
type warnLogger struct {
	mu    sync.Mutex
	warns []string
}

func (*warnLogger) Debug(string, ...any) {}
func (*warnLogger) Info(string, ...any)  {}
func (*warnLogger) Error(string, ...any) {}
func (w *warnLogger) Warn(msg string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.warns = append(w.warns, msg+" "+fmt.Sprintf("%v", args))
}
func (w *warnLogger) WithComponent(string) Logger { return w }

func scopedRule(t *testing.T, realms ...string) config.ThresholdRuleConfig {
	t.Helper()
	rules := []config.ThresholdRuleConfig{{
		ID: "scoped", EventType: []string{"LOGIN_ERROR"}, Threshold: 1, Window: time.Minute, Realms: realms,
	}}
	if err := config.NormalizeThresholdRules(rules); err != nil {
		t.Fatal(err)
	}
	return rules[0]
}

func TestRule_RealmTheTenantDoesNotHaveWarnsOnce(t *testing.T) {
	log := &warnLogger{}
	known := []string{"master", "demo"}
	realms := func(context.Context) ([]string, error) { return known, nil }
	c := NewThresholdRuleCheck(scopedRule(t, "demo", "dmeo"), &groupsByRealm{}, &openAlerts{}, nil, log, "tenant-1", realms, testResolveAfter)

	for i := 0; i < 3; i++ {
		if _, err := c.Evaluate(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(log.warns) != 1 || !strings.Contains(log.warns[0], "realm dmeo") || strings.Contains(log.warns[0], "realm demo") {
		t.Fatalf("warnings = %q, want one, naming dmeo only", log.warns)
	}

	// The realm appears and goes again: that is news again.
	known = []string{"master", "demo", "dmeo"}
	if _, err := c.Evaluate(context.Background()); err != nil {
		t.Fatal(err)
	}
	known = []string{"master", "demo"}
	if _, err := c.Evaluate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(log.warns) != 2 {
		t.Errorf("warnings after the realm came and went = %d, want 2", len(log.warns))
	}
}

// With no realm list yet, nothing can be said about a rule's realms.
func TestRule_NoRealmsKnownYet_NoRealmWarning(t *testing.T) {
	log := &warnLogger{}
	c := NewThresholdRuleCheck(scopedRule(t, "dmeo"), &groupsByRealm{}, &openAlerts{}, nil, log, "tenant-1", staticRealms(), testResolveAfter)
	if _, err := c.Evaluate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(log.warns) != 0 {
		t.Errorf("warnings = %q, want none", log.warns)
	}
}
