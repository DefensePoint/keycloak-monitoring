package fx

import (
	"context"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/alerts"
	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/domain"
	"github.com/DefensePoint/keycloak-monitoring/internal/logger"
)

// savedAlerts is an alert repository that holds nothing and records what the
// converter saves. Only the two calls ConvertEvent makes are implemented.
type savedAlerts struct {
	alerts.Repository
	saved []*domain.Alert
}

func (s *savedAlerts) GetByAlertID(context.Context, string, string) (*domain.Alert, error) {
	return nil, alerts.ErrNotFound
}

func (s *savedAlerts) Save(_ context.Context, a *domain.Alert) error {
	s.saved = append(s.saved, a)
	return nil
}

type notifiedAlerts struct{ notified []*domain.Alert }

func (n *notifiedAlerts) NotifyAlert(_ context.Context, a *domain.Alert) error {
	n.notified = append(n.notified, a)
	return nil
}

func convertWith(t *testing.T, cfg config.EventMonitorConfig, eventType string) (*savedAlerts, *notifiedAlerts) {
	t.Helper()
	repo, notifier := &savedAlerts{}, &notifiedAlerts{}
	c := &eventAlertConverterImpl{alertRepo: repo, notifier: notifier, log: logger.NewNoop(), monitorCfg: cfg}
	err := c.ConvertEvent(context.Background(), &domain.KeycloakEvent{
		TenantID: "t1", EventID: "e1", EventType: eventType, RealmName: "acme", ClientID: "app", Time: time.Now(),
	})
	if err != nil {
		t.Fatalf("ConvertEvent(%s): %v", eventType, err)
	}
	return repo, notifier
}

func TestConvertEvent_MonitorDisabled_RaisesNothing(t *testing.T) {
	off := false
	repo, notifier := convertWith(t, config.EventMonitorConfig{Enabled: &off}, "LOGIN_ERROR")
	if len(repo.saved) != 0 || len(notifier.notified) != 0 {
		t.Errorf("disabled monitor saved %d and notified %d alerts, want none", len(repo.saved), len(notifier.notified))
	}
}

// No event_monitor block: the match on ERROR, UPDATE and DELETE, with the
// severities it has always given.
func TestConvertEvent_NoBlock_BehavesAsBefore(t *testing.T) {
	cases := []struct {
		eventType string
		want      domain.AlertSeverity // "" = no alert
	}{
		{"LOGIN_ERROR", domain.AlertSeverityError},
		{"UPDATE_PASSWORD", domain.AlertSeverityWarning},
		{"DELETE_ACCOUNT", domain.AlertSeverityWarning},
		{"LOGIN", ""},
	}
	for _, tc := range cases {
		repo, notifier := convertWith(t, config.EventMonitorConfig{}, tc.eventType)
		if tc.want == "" {
			if len(repo.saved) != 0 {
				t.Errorf("%s: saved an alert, want none", tc.eventType)
			}
			continue
		}
		if len(repo.saved) != 1 || len(notifier.notified) != 1 {
			t.Errorf("%s: saved %d, notified %d, want 1 and 1", tc.eventType, len(repo.saved), len(notifier.notified))
			continue
		}
		if got := repo.saved[0].Severity; got != tc.want {
			t.Errorf("%s: severity %s, want %s", tc.eventType, got, tc.want)
		}
	}
}

func TestConvertEvent_ListReplacesBuiltInMatch(t *testing.T) {
	cfg := config.EventMonitorConfig{EventTypes: []string{"DELETE_ACCOUNT"}}

	repo, _ := convertWith(t, cfg, "DELETE_ACCOUNT")
	if len(repo.saved) != 1 || repo.saved[0].Severity != domain.AlertSeverityWarning {
		t.Errorf("DELETE_ACCOUNT: saved %v, want one warning alert", repo.saved)
	}
	for _, eventType := range []string{"LOGIN_ERROR", "UPDATE_PASSWORD"} {
		if repo, _ := convertWith(t, cfg, eventType); len(repo.saved) != 0 {
			t.Errorf("%s is not listed but raised an alert", eventType)
		}
	}
}

// A listed type alerts even when the built-in match would call it
// informational, as a warning.
func TestConvertEvent_ListedInfoTypeAlertsAsWarning(t *testing.T) {
	repo, notifier := convertWith(t, config.EventMonitorConfig{EventTypes: []string{"LOGIN"}}, "LOGIN")
	if len(repo.saved) != 1 || len(notifier.notified) != 1 {
		t.Fatalf("saved %d, notified %d, want 1 and 1", len(repo.saved), len(notifier.notified))
	}
	if got := repo.saved[0].Severity; got != domain.AlertSeverityWarning {
		t.Errorf("severity %s, want warning", got)
	}
}

// A listed error type keeps the error severity the built-in match gives it.
func TestConvertEvent_ListedErrorTypeKeepsErrorSeverity(t *testing.T) {
	repo, _ := convertWith(t, config.EventMonitorConfig{EventTypes: []string{"*_ERROR"}}, "LOGIN_ERROR")
	if len(repo.saved) != 1 || repo.saved[0].Severity != domain.AlertSeverityError {
		t.Errorf("saved %v, want one error alert", repo.saved)
	}
}
