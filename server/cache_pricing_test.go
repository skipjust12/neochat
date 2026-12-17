package server

import (
	"math"
	"neochat/provider"
	"testing"
)

func TestCachePricesAreUsedForSettlementAndAggregatedUsage(t *testing.T) {
	read, write := 0.1, 1.25
	result := provider.GenerateResult{InputTokens: 1000, OutputTokens: 10, CachedTokens: 800, CacheWriteTokens: 100, CacheReadPrice: &read, CacheWritePrice: &write}
	want := float64(100+80+125+20) / 1e6
	if got := callCostUSD(1, 2, result); math.Abs(got-want) > 1e-12 {
		t.Fatalf("cache cost=%g want=%g", got, want)
	}
	var aggregate webAnswer
	aggregate.add(result)
	aggregate.add(result)
	if got := callCostUSD(1, 2, aggregate.GenerateResult); math.Abs(got-2*want) > 1e-12 {
		t.Fatalf("tool-loop cache prices lost: cost=%g want=%g", got, 2*want)
	}
	// Without price metadata, retain the conservative cache-write estimate.
	result.CacheReadPrice = nil
	result.CacheWritePrice = nil
	if got := callCostUSD(1, 2, result); math.Abs(got-0.001045) > 1e-12 {
		t.Fatalf("unknown cache pricing=%g", got)
	}
}
