package chat

import (
	"encoding/json"
	"math"
	"testing"

	"cougarchat/internal/provider"
	"cougarchat/internal/store"
)

func TestEstimateCostCentsUsesCachedPrice(t *testing.T) {
	// $0.098 in, $0.003 cached, $0.294 out per 1M (DeepSeek Flash at 51% off).
	m := &store.Model{InputCentsPerMTok: 9.8, CachedInputCentsPerMTok: 0.3, OutputCentsPerMTok: 29.4}
	var u provider.Usage
	if err := json.Unmarshal([]byte(`{"prompt_tokens":1000000,"completion_tokens":1000000,
		"prompt_tokens_details":{"cached_tokens":400000}}`), &u); err != nil {
		t.Fatal(err)
	}
	want := 0.6*9.8 + 0.4*0.3 + 29.4
	if got := estimateCostCents(m, u); math.Abs(got-want) > 1e-9 {
		t.Fatalf("cost %v, want %v", got, want)
	}
	// No cached price known: cached tokens bill at the input price.
	m.CachedInputCentsPerMTok = 0
	if got := estimateCostCents(m, u); math.Abs(got-(9.8+29.4)) > 1e-9 {
		t.Fatalf("cost without cached price %v", got)
	}
}
