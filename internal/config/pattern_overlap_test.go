package config

import (
	"strings"
	"testing"
	"time"
)

func TestPatternsOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"LOGIN_ERROR", "LOGIN_ERROR", true},
		{"LOGIN_ERROR", "LOGIN", false},
		{"LOGIN_*", "LOGIN_ERROR", true},
		{"LOGIN_*", "LOGIN", false},
		{"LOGIN_*", "*_ERROR", true},
		{"LOGIN*", "LOGOUT*", false},
		{"*ERROR*", "LOGIN_*", true},
		{"*ERROR*", "LOGIN", false},
		{"*ERROR*", "LOGIN_ERROR", true},
		{"*", "ANYTHING", true},
		{"*", "*", true},
		{"A*B", "A*C", false},
		{"A*B", "*B", true},
		{"", "", true},
		{"", "*", true},
		{"", "A", false},
	}
	for _, c := range cases {
		if got := PatternsOverlap(c.a, c.b); got != c.want {
			t.Errorf("PatternsOverlap(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := PatternsOverlap(c.b, c.a); got != c.want {
			t.Errorf("PatternsOverlap(%q, %q) = %v, want %v", c.b, c.a, got, c.want)
		}
	}
}

// With a bad pattern in both lists, the error names the same one every time.
func TestThresholdRules_BadErrorAndErrorNotNamesErrorFirst(t *testing.T) {
	for i := 0; i < 50; i++ {
		rules := []ThresholdRuleConfig{{
			ID: "r", EventType: []string{"LOGIN_ERROR"}, Threshold: 1, Window: time.Minute,
			Error: []string{"a?"}, ErrorNot: []string{"b?"},
		}}
		err := NormalizeThresholdRules(rules)
		if err == nil || !strings.Contains(err.Error(), `error: pattern "a?"`) {
			t.Fatalf("run %d: error = %v, want the one for error: a?", i, err)
		}
	}
}
