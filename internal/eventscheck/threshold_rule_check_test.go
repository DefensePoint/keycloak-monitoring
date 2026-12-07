package eventscheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/domain"
	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
)

// groupsByRealm answers CountEventGroups from fixed groups per realm.
type groupsByRealm struct {
	groups  map[string][]keycloak.EventGroup
	errs    map[string]error
	queries []keycloak.EventGroupQuery
}

func (g *groupsByRealm) CountEventGroups(_ context.Context, q keycloak.EventGroupQuery) ([]keycloak.EventGroup, error) {
	g.queries = append(g.queries, q)
	if err := g.errs[q.Realm]; err != nil {
		return nil, err
	}
	return g.groups[q.Realm], nil
}

// openAlerts answers ListOpenAlertsByCheck from a fixed list.
type openAlerts struct {
	alerts []*domain.Alert
	err    error
}

func (o *openAlerts) ListOpenAlertsByCheck(context.Context, string, string) ([]*domain.Alert, error) {
	return o.alerts, o.err
}

// silenceClients silences alerts whose metadata names one of the clients.
type silenceClients map[string]bool

func (s silenceClients) ShouldSilence(a *domain.Alert) (bool, string) {
	if s[ruleMeta(a)["client_id"]] {
		return true, "test-silence"
	}
	return false, ""
}

func ruleMeta(a *domain.Alert) map[string]string {
	raw := map[string]any{}
	_ = json.Unmarshal([]byte(a.Metadata), &raw)
	out := map[string]string{}
	for k, v := range raw {
		out[k] = fmt.Sprint(v)
	}
	return out
}

func testRule(mutate func(r *config.ThresholdRuleConfig)) config.ThresholdRuleConfig {
	r := config.ThresholdRuleConfig{
		ID:        "login-errors",
		EventType: []string{"LOGIN_ERROR"},
		Threshold: 5,
		Window:    15 * time.Minute,
	}
	if mutate != nil {
		mutate(&r)
	}
	rules := []config.ThresholdRuleConfig{r}
	if err := config.NormalizeThresholdRules(rules); err != nil {
		panic(err)
	}
	return rules[0]
}

func byClient(r *config.ThresholdRuleConfig) { r.GroupBy = []string{"client"} }

func clientGroups(counts ...int64) []keycloak.EventGroup {
	out := make([]keycloak.EventGroup, 0, len(counts))
	for _, n := range counts {
		out = append(out, keycloak.EventGroup{Client: fmt.Sprintf("app-%d", n), Count: n})
	}
	return out
}

func newRuleCheck(rule config.ThresholdRuleConfig, counter *groupsByRealm, open *openAlerts, silencer Silencer, realms ...string) *ThresholdRuleCheck {
	if open == nil {
		open = &openAlerts{}
	}
	return NewThresholdRuleCheck(rule, counter, open, silencer, discardLogger{}, "tenant-1", staticRealms(realms...))
}

// split separates a run's alerts into group alerts, by client, and summaries,
// by realm.
func split(alerts []*domain.Alert) (groups map[string]*domain.Alert, summaries map[string]*domain.Alert) {
	groups, summaries = map[string]*domain.Alert{}, map[string]*domain.Alert{}
	for _, a := range alerts {
		if ruleMeta(a)["summary"] == "true" {
			summaries[a.RealmName] = a
		} else {
			groups[ruleMeta(a)["client_id"]] = a
		}
	}
	return groups, summaries
}

func TestRule_PerRealmAlertAtThreshold(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Count: 5}}}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { r.Severity = "critical" }), counter, nil, nil, "acme")

	ev, err := c.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(ev.Alerts) != 1 {
		t.Fatalf("alerts = %d, want 1", len(ev.Alerts))
	}
	a := ev.Alerts[0]
	if a.CheckType != "threshold_rule:login-errors" || c.GetCheckType() != a.CheckType {
		t.Errorf("check type = %q (check says %q)", a.CheckType, c.GetCheckType())
	}
	if a.TenantID != "tenant-1" || a.RealmName != "acme" || a.Severity != domain.AlertSeverityCritical ||
		a.Source != domain.AlertSourceEvent || a.Type != domain.AlertTypeSecurity || a.Status != domain.AlertStatusActive {
		t.Errorf("alert = %+v", a)
	}
	if a.ResourceType != "threshold_rule" || a.ResourceName != "login-errors" {
		t.Errorf("resource = %s/%s, want threshold_rule/login-errors", a.ResourceType, a.ResourceName)
	}
	if a.Title != "login-errors: threshold reached" {
		t.Errorf("title = %q", a.Title)
	}
	m := ruleMeta(a)
	if m["rule_id"] != "login-errors" || m["count"] != "5" || m["threshold"] != "5" || m["realm_name"] != "acme" || m["event_type"] != "LOGIN_ERROR" {
		t.Errorf("metadata = %v", m)
	}
	if !ev.EvaluatedRealms["acme"] {
		t.Error("realm acme not marked evaluated")
	}
}

func TestRule_TitleFromRule(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Count: 5}}}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { r.Title = "Too many failed logins" }), counter, nil, nil, "acme")
	ev, _ := c.Evaluate(context.Background())
	if len(ev.Alerts) != 1 || ev.Alerts[0].Title != "Too many failed logins" {
		t.Errorf("alerts = %+v", ev.Alerts)
	}
}

// A silence written as alert_type: LOGIN_ERROR matches on metadata
// event_type, which only means something for a rule on that one type.
func TestRule_NoEventTypeMetadataForWildcardOrMultiType(t *testing.T) {
	for name, types := range map[string][]string{
		"wildcard":  {"IDENTITY_PROVIDER_*_ERROR"},
		"two types": {"RESET_PASSWORD_ERROR", "UPDATE_PASSWORD_ERROR"},
	} {
		counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Count: 9}}}}
		c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { r.EventType = types }), counter, nil, nil, "acme")
		ev, _ := c.Evaluate(context.Background())
		if len(ev.Alerts) != 1 {
			t.Fatalf("%s: alerts = %d", name, len(ev.Alerts))
		}
		if _, has := ruleMeta(ev.Alerts[0])["event_type"]; has {
			t.Errorf("%s: metadata has event_type", name)
		}
	}
}

func TestRule_QueryCarriesRule(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) {
		r.Error = []string{"user_not_found"}
		r.ErrorNot = []string{"cookie_not_found"}
		r.ClientID = []string{"security-admin-console"}
		r.UserExists = true
		r.GroupBy = []string{"user"}
		r.Count = "distinct_ips"
		r.Threshold = 4
		r.Window = time.Hour
	})
	counter := &groupsByRealm{}
	c := newRuleCheck(rule, counter, nil, nil, "acme")
	before := time.Now()
	if _, err := c.Evaluate(context.Background()); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(counter.queries) != 1 {
		t.Fatalf("queries = %d, want 1", len(counter.queries))
	}
	q := counter.queries[0]
	if q.TenantID != "tenant-1" || q.Realm != "acme" || q.Min != 4 || q.Limit != 1000 || !q.UserExists || q.Count != "distinct_ips" {
		t.Errorf("query = %+v", q)
	}
	if strings.Join(q.EventTypes, ",") != "LOGIN_ERROR" || strings.Join(q.Errors, ",") != "user_not_found" ||
		strings.Join(q.ErrorsNot, ",") != "cookie_not_found" || strings.Join(q.ClientIDs, ",") != "security-admin-console" ||
		strings.Join(q.GroupBy, ",") != "user" {
		t.Errorf("query filters = %+v", q)
	}
	if got := q.To.Sub(q.From); got != time.Hour {
		t.Errorf("window = %s, want 1h", got)
	}
	if q.To.Before(before) || q.To.After(time.Now()) {
		t.Errorf("window ends at %s, want now", q.To)
	}
}

func TestRule_ScopeSkipsOtherRealms(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"a": {{Count: 9}}, "b": {{Count: 9}}}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { r.Realms = []string{"a"} }), counter, nil, nil, "a", "b")
	ev, err := c.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(counter.queries) != 1 || counter.queries[0].Realm != "a" {
		t.Errorf("queried %+v, want only realm a", counter.queries)
	}
	if !ev.EvaluatedRealms["a"] || ev.EvaluatedRealms["b"] {
		t.Errorf("evaluated realms = %v, want only a", ev.EvaluatedRealms)
	}
	if len(ev.Alerts) != 1 || ev.Alerts[0].RealmName != "a" {
		t.Errorf("alerts = %+v", ev.Alerts)
	}
}

func TestRule_GroupedAlertsHaveStableDistinctIDs(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7)}}
	rule := testRule(byClient)
	first, _ := newRuleCheck(rule, counter, nil, nil, "acme").Evaluate(context.Background())
	second, _ := newRuleCheck(rule, counter, nil, nil, "acme").Evaluate(context.Background())
	if len(first.Alerts) != 2 || len(second.Alerts) != 2 {
		t.Fatalf("alerts = %d and %d, want 2 and 2", len(first.Alerts), len(second.Alerts))
	}
	if first.Alerts[0].AlertID == first.Alerts[1].AlertID {
		t.Error("two clients share an alert ID")
	}
	g1, _ := split(first.Alerts)
	g2, _ := split(second.Alerts)
	for _, client := range []string{"app-9", "app-7"} {
		if g1[client] == nil || g2[client] == nil || g1[client].AlertID != g2[client].AlertID {
			t.Errorf("%s: alert ID not stable across runs", client)
		}
		if g1[client] != nil && g1[client].ResourceID != client {
			t.Errorf("%s: resource id = %q", client, g1[client].ResourceID)
		}
	}
	// Another realm, or another rule, is another alert.
	other, _ := newRuleCheck(rule, &groupsByRealm{groups: map[string][]keycloak.EventGroup{"other": clientGroups(9)}}, nil, nil, "other").Evaluate(context.Background())
	if other.Alerts[0].AlertID == g1["app-9"].AlertID {
		t.Error("the same client in another realm shares the alert ID")
	}
	renamed, _ := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { r.ID = "other-rule"; byClient(r) }), counter, nil, nil, "acme").Evaluate(context.Background())
	g3, _ := split(renamed.Alerts)
	if g3["app-9"].AlertID == g1["app-9"].AlertID {
		t.Error("the same client under another rule shares the alert ID")
	}
}

func TestRule_GroupKeysInMetadata(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Client: "app", User: "bob", IP: "10.0.0.1", Count: 6}}}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { r.GroupBy = []string{"client", "ip", "user"} }), counter, nil, nil, "acme")
	ev, _ := c.Evaluate(context.Background())
	if len(ev.Alerts) != 1 {
		t.Fatalf("alerts = %d", len(ev.Alerts))
	}
	m := ruleMeta(ev.Alerts[0])
	if m["client_id"] != "app" || m["username"] != "bob" || m["ip_address"] != "10.0.0.1" {
		t.Errorf("metadata = %v, want client_id, username and ip_address as the silence matchers read them", m)
	}
	for _, part := range []string{"app", "bob", "10.0.0.1", "acme"} {
		if !strings.Contains(ev.Alerts[0].Description, part) {
			t.Errorf("description %q does not mention %s", ev.Alerts[0].Description, part)
		}
	}
}

func TestRule_Cap_NewGroupsFillFreeSlotsByCount(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(5, 9, 7)}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 2 }), counter, nil, nil, "acme")
	ev, err := c.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	groups, summaries := split(ev.Alerts)
	if len(groups) != 2 || groups["app-9"] == nil || groups["app-7"] == nil {
		t.Errorf("group alerts for %v, want app-9 and app-7", keysOf(groups))
	}
	s := summaries["acme"]
	if s == nil {
		t.Fatal("no summary alert for the group left over")
	}
	if ruleMeta(s)["overflow_groups"] != "1" || !strings.Contains(s.Title, "1 more group") {
		t.Errorf("summary title %q, metadata %v", s.Title, ruleMeta(s))
	}
	if !strings.Contains(s.Metadata, "app-5") {
		t.Errorf("summary metadata %s does not list the left-over group", s.Metadata)
	}
}

func TestRule_Cap_OpenGroupsKeepTheirSlot(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 2 })
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7, 5)}}
	// Find app-5's alert, then run again with it already open.
	all, _ := newRuleCheck(testRule(byClient), counter, nil, nil, "acme").Evaluate(context.Background())
	g, _ := split(all.Alerts)
	open := &openAlerts{alerts: []*domain.Alert{g["app-5"]}}

	ev, _ := newRuleCheck(rule, counter, open, nil, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if len(groups) != 2 || groups["app-5"] == nil || groups["app-9"] == nil {
		t.Errorf("group alerts for %v, want app-5 (already open) and app-9", keysOf(groups))
	}
	if s := summaries["acme"]; s == nil || !strings.Contains(s.Metadata, "app-7") {
		t.Errorf("summary = %+v, want one naming app-7", s)
	}
}

func TestRule_Cap_IsPerRuleAcrossRealms(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{
		"a": {{Client: "a1", Count: 9}, {Client: "a2", Count: 6}},
		"b": {{Client: "b1", Count: 8}, {Client: "b2", Count: 7}},
	}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 2 }), counter, nil, nil, "a", "b")
	ev, _ := c.Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if len(groups) != 2 || groups["a1"] == nil || groups["b1"] == nil {
		t.Errorf("group alerts for %v, want the two largest across realms: a1 and b1", keysOf(groups))
	}
	if summaries["a"] == nil || summaries["b"] == nil {
		t.Errorf("summaries for %v, want one in each realm that overflowed", keysOf(summaries))
	}
}

func TestRule_Cap_SummaryNotCountedAndClearsWhenNoOverflow(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 2 })
	over := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7, 5)}}
	first, _ := newRuleCheck(rule, over, nil, nil, "acme").Evaluate(context.Background())
	_, summaries := split(first.Alerts)
	if summaries["acme"] == nil {
		t.Fatal("no summary to start from")
	}

	// Only the summary is open: it must not take one of the two slots.
	onlySummary := &openAlerts{alerts: []*domain.Alert{summaries["acme"]}}
	two := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7)}}
	ev, _ := newRuleCheck(rule, two, onlySummary, nil, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if len(groups) != 2 {
		t.Errorf("group alerts for %v, want both: an open summary uses no slot", keysOf(groups))
	}
	if len(summaries) != 0 {
		t.Error("a summary is still returned with nothing left over, so it would never resolve")
	}
}

func TestRule_SilencedGroupsTakeNoSlotAndAreNotInSummary(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 1 })
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7, 5)}}
	ev, _ := newRuleCheck(rule, counter, nil, silenceClients{"app-9": true}, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	// app-9 is still returned, so the service sees it as detected and applies
	// the silence itself; the one slot goes to the largest group that is heard.
	if groups["app-9"] == nil || groups["app-7"] == nil || groups["app-5"] != nil {
		t.Errorf("group alerts for %v, want app-9 (silenced, passed through) and app-7", keysOf(groups))
	}
	s := summaries["acme"]
	if s == nil || ruleMeta(s)["overflow_groups"] != "1" || strings.Contains(s.Metadata, "app-9") {
		t.Errorf("summary = %+v, want one group left over (app-5) and no mention of the silenced app-9", s)
	}
}

func TestRule_RealmQueryFails_OthersStillEvaluated(t *testing.T) {
	counter := &groupsByRealm{
		groups: map[string][]keycloak.EventGroup{"b": {{Count: 9}}},
		errs:   map[string]error{"a": errors.New("database unavailable")},
	}
	ev, err := newRuleCheck(testRule(nil), counter, nil, nil, "a", "b").Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v, want the failed realm skipped", err)
	}
	if ev.EvaluatedRealms["a"] || !ev.EvaluatedRealms["b"] {
		t.Errorf("evaluated realms = %v, want b only: a's open alerts must not resolve on a failed read", ev.EvaluatedRealms)
	}
	if len(ev.Alerts) != 1 || ev.Alerts[0].RealmName != "b" {
		t.Errorf("alerts = %+v, want realm b's", ev.Alerts)
	}
}

func TestRule_GroupLimitReached_SummarySaysOrMore(t *testing.T) {
	many := make([]keycloak.EventGroup, 0, 1000)
	for i := 0; i < 1000; i++ {
		many = append(many, keycloak.EventGroup{Client: fmt.Sprintf("app-%04d", i), Count: int64(2000 - i)})
	}
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": many}}
	ev, _ := newRuleCheck(testRule(byClient), counter, nil, nil, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if len(groups) != 10 {
		t.Errorf("group alerts = %d, want the default cap of 10", len(groups))
	}
	s := summaries["acme"]
	if s == nil {
		t.Fatal("no summary")
	}
	if !strings.Contains(s.Description, "or more") || ruleMeta(s)["overflow_truncated"] != "true" || ruleMeta(s)["overflow_groups"] != "990" {
		t.Errorf("summary description %q, metadata %v: want 990 or more", s.Description, ruleMeta(s))
	}
}

// Without the open alerts the check cannot tell which groups hold a slot.
// Returning nothing with an error makes the service leave every alert as it is.
func TestRule_OpenListFails_ReturnsError(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Count: 9}}}}
	ev, err := newRuleCheck(testRule(nil), counter, &openAlerts{err: errors.New("database unavailable")}, nil, "acme").Evaluate(context.Background())
	if err == nil {
		t.Fatal("no error")
	}
	if len(ev.Alerts) != 0 || len(ev.EvaluatedRealms) != 0 {
		t.Errorf("evaluation = %+v, want empty", ev)
	}
}

func TestRule_ExecuteReturnsEvaluateAlerts(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Count: 9}}}}
	alerts, err := newRuleCheck(testRule(nil), counter, nil, nil, "acme").Execute(context.Background())
	if err != nil || len(alerts) != 1 {
		t.Errorf("Execute = %d alerts, %v", len(alerts), err)
	}
}

// Every text field of an alert is stored in Postgres, which rejects a NUL.
func TestRule_AlertsHoldNoNUL(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7, 5)}}
	c := newRuleCheck(testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 1 }), counter, nil, nil, "acme")
	ev, _ := c.Evaluate(context.Background())
	if len(ev.Alerts) != 2 {
		t.Fatalf("alerts = %d, want one group and one summary", len(ev.Alerts))
	}
	for _, a := range ev.Alerts {
		for name, v := range map[string]string{"alert_id": a.AlertID, "title": a.Title, "description": a.Description,
			"resource_id": a.ResourceID, "resource_name": a.ResourceName, "metadata": a.Metadata} {
			if strings.ContainsRune(v, 0) || strings.Contains(v, `\u0000`) {
				t.Errorf("%s of %q holds a NUL: %q", name, a.Title, v)
			}
		}
	}
}

func keysOf(m map[string]*domain.Alert) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
