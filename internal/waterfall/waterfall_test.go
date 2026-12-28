package waterfall

import (
	"testing"
	"time"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

func TestInstantRLUSDCureDuringGracePeriod(t *testing.T) {
	clk := &FakeClock{Current: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)}
	eng := NewEngine(clk, 4*time.Hour)

	c := eng.NewCase(domain.Account{
		ID: "acct_grace",
		Positions: []domain.Position{
			{
				Instrument:      domain.Instrument{ID: "BTC-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200},
				QuantityMicros:  10 * fixed.ScaleUSD, // $1M notional -> $120K IM, $90K MM
				MarkPriceMicros: fixed.USD(100_000),
			},
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 110_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)}, // $108.9K eff -> BREACH_IM
		},
	})

	if _, err := eng.Step(c); err != nil {
		t.Fatal(err)
	}
	if c.State != StateMarginCallGrace {
		t.Fatalf("expected MARGIN_CALL_GRACE, got %s", c.State)
	}

	// Still inside 4h SLA -> no liquidation slices executed.
	clk.Advance(2 * time.Hour)
	if _, err := eng.Step(c); err != nil {
		t.Fatal(err)
	}
	if len(c.Slices) != 0 {
		t.Fatalf("expected zero slices during grace period, got %d", len(c.Slices))
	}

	// Post $30K RLUSD instant cure -> CURED!
	res, err := eng.CureWithCollateral(c, domain.AssetRLUSD, 30_000*fixed.ScaleUSD, fixed.USD(1))
	if err != nil {
		t.Fatal(err)
	}
	if c.State != StateCured || res.EffectiveCollateralUSD < res.CrossIM {
		t.Fatalf("expected CURED above IM, got state=%s eff=%v im=%v", c.State, res.EffectiveCollateralUSD, res.CrossIM)
	}
}

func TestTimeTravelGraceExpiryTriggersLiquidityAwareDeleveraging(t *testing.T) {
	clk := &FakeClock{Current: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)}
	eng := NewEngine(clk, 4*time.Hour)

	c := eng.NewCase(domain.Account{
		ID: "acct_liq",
		Positions: []domain.Position{
			{
				Instrument:      domain.Instrument{ID: "ILLIQ-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetETH, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200, AdvUSD: fixed.USD(10_000_000)},
				QuantityMicros:  500 * fixed.ScaleUSD, // Thin book (45 bps slippage)
				MarkPriceMicros: fixed.USD(1_000),
			},
			{
				Instrument:      domain.Instrument{ID: "BTC-PERP-DEEP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200, AdvUSD: fixed.USD(5_000_000_000)},
				QuantityMicros:  5 * fixed.ScaleUSD, // Deep book (10 bps slippage)
				MarkPriceMicros: fixed.USD(100_000),
			},
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 110_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)}, // $108.9K eff < $120K IM
		},
	})

	if _, err := eng.Step(c); err != nil {
		t.Fatal(err)
	}
	if c.State != StateMarginCallGrace {
		t.Fatalf("expected MARGIN_CALL_GRACE, got %s", c.State)
	}

	// Fast-forward past 4h grace deadline.
	clk.Advance(4*time.Hour + time.Minute)
	res, err := eng.Step(c)
	if err != nil {
		t.Fatal(err)
	}
	if c.State != StateCured {
		t.Fatalf("expected CURED after partial deleveraging, got state=%s eff=%v im=%v", c.State, res.EffectiveCollateralUSD, res.CrossIM)
	}
	if len(c.Slices) == 0 {
		t.Fatalf("expected at least one liquidation slice")
	}
	// Liquidity-aware sorter must unwind the deep BTC book BEFORE the illiquid book.
	if c.Slices[0].InstrumentID != "BTC-PERP-DEEP" {
		t.Fatalf("expected first slice on BTC-PERP-DEEP, got %s", c.Slices[0].InstrumentID)
	}
	if len(c.Events) < 3 {
		t.Fatalf("expected immutable audit event trail, got %d events", len(c.Events))
	}
}
