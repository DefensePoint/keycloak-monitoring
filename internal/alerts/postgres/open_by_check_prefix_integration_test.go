package postgres

import (
	"context"
	"sort"
	"testing"

	"github.com/DefensePoint/keycloak-monitoring/internal/domain"
)

// The open alerts of every check whose type starts with a prefix, across
// tenants: how the alerts of threshold rules no longer configured are found.
func TestListOpenByCheckPrefix(t *testing.T) {
	repo, tenant := newOpenByCheckRepo(t)
	other := tenant + "-other"
	prefix := "prefix-test-" + tenant + ":"

	seedCheckAlert(t, repo, tenant, "active", prefix+"rule-a", domain.AlertStatusActive)
	seedCheckAlert(t, repo, tenant, "acknowledged", prefix+"rule-b", domain.AlertStatusAcknowled)
	seedCheckAlert(t, repo, other, "other-tenant", prefix+"rule-a", domain.AlertStatusActive)
	seedCheckAlert(t, repo, tenant, "resolved", prefix+"rule-a", domain.AlertStatusResolved)
	seedCheckAlert(t, repo, tenant, "ignored", prefix+"rule-a", domain.AlertStatusIgnored)
	// The prefix without its colon is another check's type, and so is a type
	// that only resembles it.
	seedCheckAlert(t, repo, tenant, "no-colon", "prefix-test-"+tenant, domain.AlertStatusActive)
	seedCheckAlert(t, repo, tenant, "lookalike", "x"+prefix+"rule-a", domain.AlertStatusActive)

	ids := func(prefix string) []string {
		t.Helper()
		list, err := repo.ListOpenByCheckPrefix(context.Background(), prefix)
		if err != nil {
			t.Fatalf("ListOpenByCheckPrefix(%q): %v", prefix, err)
		}
		var out []string
		for _, a := range list {
			out = append(out, a.TenantID[len(tenant):]+"/"+a.AlertID)
		}
		sort.Strings(out)
		return out
	}

	got := ids(prefix)
	want := []string{"-other/other-tenant", "/acknowledged", "/active"}
	if len(got) != len(want) {
		t.Fatalf("open alerts = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("open alerts = %v, want %v", got, want)
		}
	}

	// % and _ in a prefix are literal, not wildcards.
	if got := ids("prefix-test-" + tenant + "_"); len(got) != 0 {
		t.Errorf("prefix ending in _ matched %v, want nothing", got)
	}
	if got := ids("prefix-test-%:"); len(got) != 0 {
		t.Errorf("prefix holding %% matched %v, want nothing", got)
	}
}
