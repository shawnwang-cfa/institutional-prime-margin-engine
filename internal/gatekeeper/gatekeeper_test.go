package gatekeeper

import (
	"fmt"
	"sync"
	"testing"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

func btcPerp() domain.Instrument {
	return domain.Instrument{
		ID:            "BTC-PERP",
		Type:          domain.InstrumentPerp,
		BaseAsset:     domain.AssetBTC,
		QuoteAsset:    domain.AssetRLUSD,
		BaseMarginBps: 1200,
		BasisAddOnBps: 100,
	}
}

func TestFourTierAdmissionAndReduceOnlyBypass(t *testing.T) {
	gk := NewGatekeeper(nil, 64)
	gk.UpsertAccount(domain.Account{
		ID:   "fund_alpha",
		Name: "Alpha Quant Fund",
		Collaterals: []domain.Collateral{
			// $200K RLUSD -> $198K effective after 1% haircut
			{Asset: domain.AssetRLUSD, QuantityMicros: 200_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
		},
	})

	// 1. $1M long BTC-PERP -> $120K IM (60.6% utilization) -> ALLOW
	d1, err := gk.CheckOrder(PreTradeOrderRequest{
		OrderID: "ord_1", AccountID: "fund_alpha", Instrument: btcPerp(),
		DeltaQtyMicros: 10 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), Commit: true,
	})
	if err != nil || !d1.Allowed || d1.Code != DecisionAllow {
		t.Fatalf("expected ALLOW, got decision=%+v err=%v", d1, err)
	}

	// 2. Add $400K long BTC-PERP -> $168K IM (84.8% utilization) -> ALLOW_WARN_75PCT
	d2, err := gk.CheckOrder(PreTradeOrderRequest{
		OrderID: "ord_2", AccountID: "fund_alpha", Instrument: btcPerp(),
		DeltaQtyMicros: 4 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), Commit: true,
	})
	if err != nil || !d2.Allowed || d2.Code != DecisionAllowWarn75Pct {
		t.Fatalf("expected ALLOW_WARN_75PCT, got decision=%+v err=%v", d2, err)
	}

	// 3. Add $500K more -> $228K IM (> $198K eff) -> HARD_REJECT_NEW_RISK
	d3, err := gk.CheckOrder(PreTradeOrderRequest{
		OrderID: "ord_3", AccountID: "fund_alpha", Instrument: btcPerp(),
		DeltaQtyMicros: 5 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), Commit: true,
	})
	if err != nil || d3.Allowed || d3.Code != DecisionRejectIMBreach {
		t.Fatalf("expected HARD_REJECT_NEW_RISK, got decision=%+v err=%v", d3, err)
	}

	// 4. Flagging reduce_only on a risk-increasing order must be rejected.
	d4, err := gk.CheckOrder(PreTradeOrderRequest{
		OrderID: "ord_4", AccountID: "fund_alpha", Instrument: btcPerp(),
		DeltaQtyMicros: 1 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), ReduceOnly: true, Commit: true,
	})
	if err != nil || d4.Allowed {
		t.Fatalf("expected reduce_only risk-increasing order to be rejected, got %+v err=%v", d4, err)
	}

	// 5. Simulate an already-breached account: Reduce-Only order cutting risk must be allowed!
	gk.UpsertAccount(domain.Account{
		ID:   "fund_breached",
		Name: "Breached Desk",
		Positions: []domain.Position{
			{Instrument: btcPerp(), QuantityMicros: 20 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000)}, // $240K IM
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 220_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)}, // $217.8K eff
		},
	})
	// Reduce by -1 BTC ($240K -> $228K IM, still > $217.8K eff collateral) -> ALLOW_REDUCE_ONLY
	d5, err := gk.CheckOrder(PreTradeOrderRequest{
		OrderID: "ord_5", AccountID: "fund_breached", Instrument: btcPerp(),
		DeltaQtyMicros: -1 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), ReduceOnly: true, Commit: true,
	})
	if err != nil || !d5.Allowed || d5.Code != DecisionAllowReduceOnly {
		t.Fatalf("expected ALLOW_REDUCE_ONLY, got decision=%+v err=%v", d5, err)
	}
}

func TestConcurrentShardedMultiAccountChecks(t *testing.T) {
	gk := NewGatekeeper(nil, 64)
	const numAccounts = 64
	for i := 0; i < numAccounts; i++ {
		gk.UpsertAccount(domain.Account{
			ID: fmt.Sprintf("inst_%d", i),
			Collaterals: []domain.Collateral{
				{Asset: domain.AssetUSDC, QuantityMicros: 5_000_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
			},
		})
	}

	var wg sync.WaitGroup
	errCh := make(chan error, numAccounts*20)
	for i := 0; i < numAccounts; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("inst_%d", idx)
			for j := 0; j < 20; j++ {
				_, err := gk.CheckOrder(PreTradeOrderRequest{
					OrderID:         fmt.Sprintf("o_%d_%d", idx, j),
					AccountID:       id,
					Instrument:      btcPerp(),
					DeltaQtyMicros:  1 * fixed.ScaleUSD,
					MarkPriceMicros: fixed.USD(100_000),
					Commit:          true,
				})
				if err != nil {
					errCh <- err
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent check error: %v", err)
	}

	stats := gk.GetStats()
	if stats.AllowedTotal != numAccounts*20 {
		t.Fatalf("expected %d allowed orders, got %+v", numAccounts*20, stats)
	}
}
