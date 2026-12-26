package margin

import (
	"testing"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

func TestBasisTradeCapitalEfficiency(t *testing.T) {
	eng := NewEngine()
	// $10M BTC spot long + $10M BTC perp short (market-neutral basis trade).
	acct := domain.Account{
		ID:   "acct_mm_basis",
		Name: "Market Maker Basis Desk",
		Positions: []domain.Position{
			{
				Instrument:      domain.Instrument{ID: "BTC-SPOT", Type: domain.InstrumentSpot, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200, BasisAddOnBps: 100},
				QuantityMicros:  100 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(100_000),
			},
			{
				Instrument:      domain.Instrument{ID: "BTC-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200, BasisAddOnBps: 100},
				QuantityMicros:  -100 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(100_000),
			},
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 500_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
		},
	}

	res, err := eng.Evaluate(acct)
	if err != nil {
		t.Fatalf("evaluate failed: %v", err)
	}
	// Isolated IM = 12% * $20M = $2.4M. Cross IM = $0 scenario loss + 1% * $10M basis add-on = $100K.
	if res.IsolatedIM != fixed.USD(2_400_000) {
		t.Fatalf("unexpected isolated IM: %v", res.IsolatedIM)
	}
	if res.CrossIM != fixed.USD(100_000) {
		t.Fatalf("unexpected cross IM: %v", res.CrossIM)
	}
	if res.CapitalEfficiencyBps < 9000 {
		t.Fatalf("expected >= 90%% capital efficiency on matched basis trade, got %d bps", res.CapitalEfficiencyBps)
	}
	if res.Status != domain.StatusOK {
		t.Fatalf("expected OK status, got %s", res.Status)
	}
}

func TestWrongWayRiskTriggersOnDirectionalCryptoCollateral(t *testing.T) {
	eng := NewEngine()
	acct := domain.Account{
		ID:   "acct_wwr",
		Name: "Directional Crypto Fund",
		Positions: []domain.Position{
			{
				Instrument:      domain.Instrument{ID: "BTC-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200},
				QuantityMicros:  100 * fixed.ScaleUSD, // $10M long BTC beta
				MarkPriceMicros: fixed.USD(100_000),
			},
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetBTC, QuantityMicros: 30 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000)},
		},
	}

	res, err := eng.Evaluate(acct)
	if err != nil {
		t.Fatalf("evaluate failed: %v", err)
	}
	btcVal := res.CollateralBreakdown[0]
	if btcVal.WrongWayRiskBps != 1000 {
		t.Fatalf("expected full 1000 bps WWR haircut penalty, got %d bps", btcVal.WrongWayRiskBps)
	}
	if btcVal.TotalHaircutBps != 2500 {
		t.Fatalf("expected 1500 base + 1000 WWR = 2500 bps total haircut, got %d bps", btcVal.TotalHaircutBps)
	}
}

func TestStablecoinDepegAndConcentrationSurcharges(t *testing.T) {
	eng := NewEngine()
	acct := domain.Account{
		ID:   "acct_depeg",
		Name: "Multi-Collateral Institutional Desk",
		Positions: []domain.Position{
			{
				Instrument:      domain.Instrument{ID: "EUR-USD-FWD", Type: domain.InstrumentFXForward, BaseAsset: domain.AssetEUR, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 300},
				QuantityMicros:  10_000_000 * fixed.ScaleUSD,
				MarkPriceMicros: fixed.USD(1),
			},
		},
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 800_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1), PegDeviationBps: 30}, // 80% conc + 15 bps above free band
			{Asset: domain.AssetUSTB, QuantityMicros: 200_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
		},
	}

	res, err := eng.Evaluate(acct)
	if err != nil {
		t.Fatalf("evaluate failed: %v", err)
	}
	rlusdVal := res.CollateralBreakdown[0]
	// Depeg surcharge: (30-15)*5 = 75 bps. Concentration: (80%-60%)=20% -> 2 steps * 150 bps = 300 bps.
	if rlusdVal.DepegSurchargeBps != 75 {
		t.Fatalf("expected 75 bps depeg surcharge, got %d", rlusdVal.DepegSurchargeBps)
	}
	if rlusdVal.ConcentrationBps != 300 {
		t.Fatalf("expected 300 bps concentration surcharge, got %d", rlusdVal.ConcentrationBps)
	}
}

func TestMarginStatusTransitions(t *testing.T) {
	eng := NewEngine()
	pos := []domain.Position{
		{
			Instrument:      domain.Instrument{ID: "ETH-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetETH, QuoteAsset: domain.AssetUSDC, BaseMarginBps: 1200},
			QuantityMicros:  1000 * fixed.ScaleUSD, // $1M notional -> $120K scenario loss at -12%
			MarkPriceMicros: fixed.USD(1_000),
		},
	}

	cases := []struct {
		name string
		usdc int64
		want domain.MarginStatus
	}{
		{"ok", 200_000, domain.StatusOK},              // eff = $198K, util = 60.6%
		{"warn_75pct", 140_000, domain.StatusWarn75Pct}, // eff = $138.6K, util = 86.5%
		{"breach_im", 110_000, domain.StatusBreachIM},   // eff = $108.9K (< $120K IM, >= $90K MM)
		{"liq_mm", 80_000, domain.StatusLiquidationMM},  // eff = $79.2K (< $90K MM)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acct := domain.Account{
				ID:          tc.name,
				Positions:   pos,
				Collaterals: []domain.Collateral{{Asset: domain.AssetUSDC, QuantityMicros: tc.usdc * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)}},
			}
			res, err := eng.Evaluate(acct)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != tc.want {
				t.Fatalf("expected status %s, got %s (eff=%v, im=%v, mm=%v)", tc.want, res.Status, res.EffectiveCollateralUSD, res.CrossIM, res.MaintenanceMargin)
			}
		})
	}
}
