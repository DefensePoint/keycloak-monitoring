package eventscheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/DefensePoint/keycloak-monitoring/internal/alerts"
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

// openAlerts answers ListOpenAlertsByCheck from a fixed list, and
// GetAlertByID from that list and from stored, the alerts that are not open.
type openAlerts struct {
	alerts []*domain.Alert
	stored []*domain.Alert
	err    error
	getErr error
}

func (o *openAlerts) GetAlertByID(_ context.Context, _, alertID string) (*domain.Alert, error) {
	if o.getErr != nil {
		return nil, o.getErr
	}
	for _, a := range append(append([]*domain.Alert{}, o.alerts...), o.stored...) {
		if a.AlertID == alertID {
			return a, nil
		}
	}
	return nil, alertspkg.ErrNotFound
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
	return NewThresholdRuleCheck(rule, counter, open, silencer, discardLogger{}, "tenant-1", staticRealms(realms...), testResolveAfter)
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

// alertOf returns the alert the rule builds for one client group in acme.
func alertOf(t *testing.T, client string, count int64) *domain.Alert {
	t.Helper()
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": {{Client: client, Count: count}}}}
	ev, err := newRuleCheck(testRule(byClient), counter, nil, nil, "acme").Evaluate(context.Background())
	if err != nil || len(ev.Alerts) != 1 {
		t.Fatalf("alertOf(%s): %d alerts, %v", client, len(ev.Alerts), err)
	}
	return ev.Alerts[0]
}

// Silencing a group whose alert is already open must free its slot: the
// alert stays open, unannounced, for as long as the group stays over the
// threshold, and would otherwise shut every other group out.
func TestRule_SilencedOpenGroupFreesItsSlot(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 1 })
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7)}}
	open := &openAlerts{alerts: []*domain.Alert{alertOf(t, "app-9", 9)}}

	ev, _ := newRuleCheck(rule, counter, open, silenceClients{"app-9": true}, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if groups["app-7"] == nil || len(summaries) != 0 {
		t.Errorf("group alerts for %v, summaries %d: want app-7 to get the slot the silenced app-9 gave up", keysOf(groups), len(summaries))
	}
	if groups["app-9"] == nil {
		t.Error("the silenced group is no longer reported as detected, so its open alert would resolve")
	}
}

// With more groups than one count returns, a group missing from the result
// may still be over the threshold. The realm must not count as evaluated, or
// its open alerts would resolve as cleared.
func TestRule_GroupLimitReached_RealmIsNotEvaluated(t *testing.T) {
	many := make([]keycloak.EventGroup, 0, 1000)
	for i := 0; i < 1000; i++ {
		many = append(many, keycloak.EventGroup{Client: fmt.Sprintf("app-%04d", i), Count: int64(2000 - i)})
	}
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": many, "small": clientGroups(9)}}
	ev, _ := newRuleCheck(testRule(byClient), counter, nil, nil, "acme", "small").Evaluate(context.Background())
	if ev.EvaluatedRealms["acme"] {
		t.Error("realm acme is marked evaluated although its count was cut off at the limit")
	}
	if !ev.EvaluatedRealms["small"] {
		t.Error("realm small, counted in full, is not marked evaluated")
	}
	_, summaries := split(ev.Alerts)
	if s := summaries["acme"]; s == nil || !strings.Contains(s.Title, "or more") {
		t.Errorf("summary title %v does not say \"or more\"; a notification shows the title", summaries["acme"])
	}
}

// A group someone marked ignored, or resolved by hand while it was still over
// the threshold, keeps its status when saved. It must not win a slot poll
// after poll in place of a group that would be heard.
func TestRule_IgnoredAndHandResolvedGroupsTakeNoSlot(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 1 })
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 8, 7)}}

	ignored := alertOf(t, "app-9", 9)
	ignored.Status = domain.AlertStatusIgnored
	handResolved := alertOf(t, "app-8", 8)
	handResolved.Status = domain.AlertStatusResolved
	handResolved.LastSeen = time.Now() // seen on the last poll: still detected
	open := &openAlerts{stored: []*domain.Alert{ignored, handResolved}}

	ev, _ := newRuleCheck(rule, counter, open, nil, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if groups["app-7"] == nil {
		t.Errorf("group alerts for %v: want app-7 to get the one slot", keysOf(groups))
	}
	if groups["app-9"] == nil || groups["app-8"] == nil {
		t.Errorf("group alerts for %v: the ignored and hand-resolved groups must still be reported as detected", keysOf(groups))
	}
	if len(summaries) != 0 {
		t.Errorf("summaries = %d, want none: nothing is left over", len(summaries))
	}
}

// A resolved alert whose condition went away and has come back is a new
// occurrence, and competes for a slot like any new group.
func TestRule_RecurredGroupTakesASlot(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 1 })
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9, 7)}}
	recurred := alertOf(t, "app-9", 9)
	recurred.Status = domain.AlertStatusResolved
	recurred.LastSeen = time.Now().Add(-10 * testResolveAfter)

	ev, _ := newRuleCheck(rule, counter, &openAlerts{stored: []*domain.Alert{recurred}}, nil, "acme").Evaluate(context.Background())
	groups, summaries := split(ev.Alerts)
	if groups["app-9"] == nil || groups["app-7"] != nil || summaries["acme"] == nil {
		t.Errorf("group alerts for %v, summaries %d: want app-9 in the slot and app-7 in the summary", keysOf(groups), len(summaries))
	}
}

// A candidate whose stored alert cannot be read is left alone this run, as
// the service leaves it: taking it for new could reopen an ignored alert.
func TestRule_LookupFails_CandidateWaits(t *testing.T) {
	counter := &groupsByRealm{groups: map[string][]keycloak.EventGroup{"acme": clientGroups(9)}}
	open := &openAlerts{getErr: errors.New("database unavailable")}
	ev, err := newRuleCheck(testRule(byClient), counter, open, nil, "acme").Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	groups, summaries := split(ev.Alerts)
	if groups["app-9"] == nil || len(summaries) != 0 {
		t.Errorf("group alerts for %v, summaries %d: want the group passed to the service, which skips it on the same failed read", keysOf(groups), len(summaries))
	}
}

// One realm's count fails while it has an open alert: that alert keeps its
// slot, is not reported again and is not resolved, and the other realm's new
// group has to wait in the summary.
func TestRule_RealmQueryFails_ItsOpenAlertKeepsItsSlot(t *testing.T) {
	rule := testRule(func(r *config.ThresholdRuleConfig) { byClient(r); r.MaxOpenAlerts = 1 })
	inA := alertOf(t, "a1", 9)
	inA.RealmName = "a"
	counter := &groupsByRealm{
		groups: map[string][]keycloak.EventGroup{"b": {{Client: "b1", Count: 8}}},
		errs:   map[string]error{"a": errors.New("database unavailable")},
	}
	ev, err := newRuleCheck(rule, counter, &openAlerts{alerts: []*domain.Alert{inA}}, nil, "a", "b").Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	groups, summaries := split(ev.Alerts)
	if len(groups) != 0 {
		t.Errorf("group alerts for %v, want none: the one slot is held by realm a's open alert", keysOf(groups))
	}
	if summaries["b"] == nil {
		t.Error("realm b's group is in no summary")
	}
	if ev.EvaluatedRealms["a"] {
		t.Error("realm a is marked evaluated, so its open alert would resolve on a failed read")
	}
}

func keysOf(m map[string]*domain.Alert) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
