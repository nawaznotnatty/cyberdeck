package engine

import (
"context"
"sync"
"testing"

"cyberdeck/internal/domain"
"cyberdeck/internal/infra/store"
)

func TestContractEngineDiffHaltAndBareLocalVars(t *testing.T) {
st, err := store.Open(t.TempDir())
if err != nil {
t.Fatalf("store.Open: %v", err)
}
err = st.UpdateDeck(func(d *domain.Deck) error {
*d = domain.Deck{
ID:         "d1",
ActivePage: "p1",
Pages: []domain.Page{{
ID: "p1",
Widgets: []domain.MultiSpanWidget{
{
ID:        "w1",
LocalVars: map[string]any{"cpu_usage": 85.0, "warning_threshold": 80.0},
FeedbackBindings: []domain.Feedback{{
Mode:           "advanced",
TargetProperty: "color",
Expr:           domain.Expression{Source: "cpu_usage > warning_threshold ? \"#ff3333\" : \"#33ff33\""},
}},
},
{
ID: "w2",
FeedbackBindings: []domain.Feedback{{
Mode:           "advanced",
TargetProperty: "ratio",
Expr:           domain.Expression{Source: "100 / (cpu - 50)"},
}},
},
},
}},
}
return nil
})
if err != nil {
t.Fatalf("UpdateDeck: %v", err)
}

eng := NewEngine(st)
defer eng.Close()

var mu sync.Mutex
var got []store.Delta
unsub := st.Subscribe(func(d store.Delta) {
if d.Kind == store.DeltaFeedback {
mu.Lock()
got = append(got, d)
mu.Unlock()
}
})
defer unsub()

ctx := context.Background()
eng.EvaluatePage(ctx, "p1", domain.TelemetrySnapshot{CPUPercent: 50})
mu.Lock()
firstCount := len(got)
mu.Unlock()
if firstCount != 2 {
t.Fatalf("first EvaluatePage emitted %d feedback deltas, want 2 (w1 color + w2 feedback_error): %+v", firstCount, got)
}

// Second call with identical inputs: w1 unchanged (diffed), w2 halted (no spam) -> 0 new deltas
eng.EvaluatePage(ctx, "p1", domain.TelemetrySnapshot{CPUPercent: 50})
mu.Lock()
secondCount := len(got)
mu.Unlock()
if secondCount != firstCount {
t.Fatalf("unchanged/halted second EvaluatePage emitted %d extra deltas, want 0", secondCount-firstCount)
}

// InvalidateWidget clears halt for w2 so it recovers on next evaluation
eng.InvalidateWidget("w2")
eng.EvaluatePage(ctx, "p1", domain.TelemetrySnapshot{CPUPercent: 75})
mu.Lock()
thirdCount := len(got)
mu.Unlock()
if thirdCount != firstCount+1 {
t.Fatalf("after InvalidateWidget(w2), emitted %d new deltas, want 1", thirdCount-firstCount)
}
}
