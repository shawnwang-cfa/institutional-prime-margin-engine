package gatekeeper

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/margin"
)

func seedBenchAccount(id string) domain.Account {
	return domain.Account{
		ID:   id,
		Name: "Bench Account",
		Positions: []domain.Position{
			{
				Instrument:      domain.Instrument{ID: "BTC-SPOT", Type: domain.InstrumentSpot, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200, BasisAddOnBps: 100},
				QuantityMicros:  50 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(100_000),
			},
			{
				Instrument:      domain.Instrument{ID: "BTC-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200, BasisAddOnBps: 100},
				QuantityMicros:  -45 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(100_000),
			},
			{
				Instrument:      domain.Instrument{ID: "EUR-USD-FWD", Type: domain.InstrumentFXForward, BaseAsset: domain.AssetEUR, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 300},
				QuantityMicros:  5_000_000 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(1),
			},
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 2_000_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
			{Asset: domain.AssetUSTB, QuantityMicros: 1_000_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
		},
	}
}

func BenchmarkMarginEvaluateBasisTrade(b *testing.B) {
	eng := margin.NewEngine()
	acct := seedBenchAccount("bench_eval")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.Evaluate(acct); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPreTradeCheckSingleAccount(b *testing.B) {
	gk := NewGatekeeper(nil, 64)
	gk.UpsertAccount(seedBenchAccount("acct_single"))
	req := PreTradeOrderRequest{
		OrderID:         "bench",
		AccountID:       "acct_single",
		Instrument:      btcPerp(),
		DeltaQtyMicros:  1 * fixed.ScaleUSD,
		MarkPriceMicros: fixed.USD(100_000),
		Commit:          false,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := gk.CheckOrder(req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPreTradeCheckParallelSharded(b *testing.B) {
	const accounts = 256
	gk := NewGatekeeper(nil, 64)
	ids := make([]string, accounts)
	for i := 0; i < accounts; i++ {
		id := fmt.Sprintf("bench_%d", i)
		ids[i] = id
		gk.UpsertAccount(seedBenchAccount(id))
	}
	var seq atomic.Uint64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		inst := btcPerp()
		for pb.Next() {
			n := seq.Add(1)
			id := ids[n%accounts]
			if _, err := gk.CheckOrder(PreTradeOrderRequest{
				OrderID:         "par",
				AccountID:       id,
				Instrument:      inst,
				DeltaQtyMicros:  1 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(100_000),
				Commit:          false,
			}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
