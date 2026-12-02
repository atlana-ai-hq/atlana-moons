package budget

import (
	"errors"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func TestMeter(t *testing.T) {
	tests := []struct {
		name   string
		limit  int
		usages []provider.Usage
		raise  int
		want   bool // Check fails
	}{
		{"unlimited", 0, []provider.Usage{{In: 1e6, Out: 1e6}}, -1, false},
		{"under", 100, []provider.Usage{{In: 40, Out: 20}}, -1, false},
		{"at the limit", 100, []provider.Usage{{In: 60, Out: 40}}, -1, true},
		{"over after two calls", 100, []provider.Usage{{In: 40, Out: 20}, {In: 40, Out: 20}}, -1, true},
		{"raised", 100, []provider.Usage{{In: 90, Out: 20}}, 500, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.limit, Totals{In: 1000, Out: 1000})
			for _, u := range tc.usages {
				m.Add(u)
			}
			if tc.raise >= 0 {
				m.SetLimit(tc.raise)
			}
			err := m.Check()
			if (err != nil) != tc.want {
				t.Fatalf("Check() = %v", err)
			}
			var pe *provider.Error
			if err != nil && (!errors.As(err, &pe) || pe.Code != provider.CodeBudgetExceeded) {
				t.Errorf("error %v isn't budget_exceeded", err)
			}
			s := m.Snapshot()
			if s.Moon.Tokens() != 2000+s.Session.Tokens() {
				t.Errorf("moon totals %+v don't include earlier sessions", s)
			}
		})
	}
}
