package costs

import (
	"testing"

	"vibecockpit/internal/provider"
)

func TestGGUFHasNoAPITokenCharge(t *testing.T) {
	tokens := provider.TokenUsage{InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 100, CacheWriteTokens: 100}
	for _, model := range []string{"Qwen3.6-35B-A3B-UD-IQ3_S.gguf", "unsloth/Qwen3.8-27B-GGUF:UD-Q6_K_XL"} {
		if got := EstimateCost(model, tokens); got != 0 {
			t.Errorf("%s: expected zero API charge, got %f", model, got)
		}
	}
	for _, model := range []string{"claude-sonnet-4-6", "Qwen-cloud", "unknown"} {
		if got := EstimateCost(model, tokens); got <= 0 {
			t.Errorf("%s: paid/default price unexpectedly zero", model)
		}
	}
}
