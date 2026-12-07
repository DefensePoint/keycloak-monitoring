package domain

import "testing"

func TestRiskExplanationApplies(t *testing.T) {
	level := func(v int) *int { return &v }
	cases := []struct {
		name        string
		explanation *RiskExplanation
		eventLevel  *int
		want        bool
	}{
		{"same level", &RiskExplanation{RiskLevel: level(3)}, level(3), true},
		{"fallback level applied", &RiskExplanation{RiskLevel: level(1)}, level(3), false},
		{"explanation without a level", &RiskExplanation{}, level(3), true},
		{"event without a level", &RiskExplanation{RiskLevel: level(3)}, nil, true},
		{"no explanation", nil, level(3), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.explanation.Applies(tc.eventLevel); got != tc.want {
				t.Errorf("Applies = %v, want %v", got, tc.want)
			}
		})
	}
}
