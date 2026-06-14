package ingest

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
)

// Price is the per-1k-token cost for a model.
type Price struct {
	InputPer1k  float64 `json:"input_per_1k"`
	OutputPer1k float64 `json:"output_per_1k"`
}

// Pricing maps model name -> Price, loaded from an optional pricing.json. It is
// safe for concurrent reads. Lookups are case-insensitive and fall back to a
// prefix match so e.g. "gpt-4o-2024-08-06" can match a "gpt-4o" entry.
type Pricing struct {
	mu     sync.RWMutex
	byName map[string]Price
}

// LoadPricing reads model pricing from path. An empty path yields an empty
// (but usable) table.
func LoadPricing(path string) (*Pricing, error) {
	p := &Pricing{byName: map[string]Price{}}
	if path == "" {
		return p, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw := map[string]Price{}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	for k, v := range raw {
		p.byName[strings.ToLower(k)] = v
	}
	return p, nil
}

// Cost computes the cost for a generation, or returns ok=false when the model
// is unknown. Never panics on unknown models.
func (p *Pricing) Cost(model string, inputTokens, outputTokens int64) (float64, bool) {
	if p == nil || model == "" {
		return 0, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	price, ok := p.byName[strings.ToLower(model)]
	if !ok {
		// Prefix fallback: longest matching key wins.
		lm := strings.ToLower(model)
		best := ""
		for k := range p.byName {
			if strings.HasPrefix(lm, k) && len(k) > len(best) {
				best = k
			}
		}
		if best == "" {
			return 0, false
		}
		price = p.byName[best]
	}
	cost := float64(inputTokens)/1000*price.InputPer1k + float64(outputTokens)/1000*price.OutputPer1k
	return cost, true
}
