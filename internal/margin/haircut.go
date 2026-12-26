package margin

import (
	"fmt"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

// HaircutPolicy defines tiered base haircuts and dynamic risk surcharges.
type HaircutPolicy struct {
	BaseHaircutBps          map[domain.Asset]fixed.Bps
	DepegThresholdBps       fixed.Bps // Stablecoin peg deviation free band before surcharge (e.g., 15 bps)
	DepegSlopeMultiplier    int64     // Extra haircut bps per 1 bps deviation above threshold
	StableConcentrationCap  fixed.Bps // Concentration threshold (e.g., 6000 = 60%)
	StableConcentrationStep fixed.Bps // Surcharge per 10% excess above cap
	CryptoWWRPenaltyBps     fixed.Bps // Wrong-Way Risk add-on when net long crypto posts crypto collateral
	LiquidityADVThresholdBp fixed.Bps // Position > X bps of ADV triggers liquidity haircut
	LiquidityMaxSurchargeBp fixed.Bps
}

func DefaultHaircutPolicy() HaircutPolicy {
	return HaircutPolicy{
		BaseHaircutBps: map[domain.Asset]fixed.Bps{
			domain.AssetRLUSD: 100,  // 1.00%
			domain.AssetUSDC:  100,  // 1.00%
			domain.AssetUSTB:  150,  // 1.50%
			domain.AssetEUR:   250,  // 2.50%
			domain.AssetCAD:   250,  // 2.50%
			domain.AssetBTC:   1500, // 15.00%
			domain.AssetETH:   2000, // 20.00%
		},
		DepegThresholdBps:       15,
		DepegSlopeMultiplier:    5,
		StableConcentrationCap:  6000, // 60%
		StableConcentrationStep: 150,  // +1.5% haircut per 10% excess above 60%
		CryptoWWRPenaltyBps:     1000, // +10.0% WWR haircut on correlated crypto collateral
		LiquidityADVThresholdBp: 500,  // 5% of ADV
		LiquidityMaxSurchargeBp: 1500, // capped at +15%
	}
}

// ValueCollateral computes gross and haircut-adjusted effective collateral values,
// incorporating stablecoin depeg penalties, concentration surcharges, ADV liquidity
// add-ons, and Wrong-Way Risk (WWR) penalties tied to the account's net crypto delta.
func ValueCollateral(
	collaterals []domain.Collateral,
	netCryptoDeltaUSD fixed.MicroUSD,
	grossPositionNotionalUSD fixed.MicroUSD,
	policy HaircutPolicy,
) ([]domain.CollateralValuation, fixed.MicroUSD, fixed.MicroUSD, error) {
	if len(collaterals) == 0 {
		return nil, 0, 0, nil
	}

	// First pass: calculate total gross collateral value to evaluate concentration ratios.
	grossValues := make([]fixed.MicroUSD, len(collaterals))
	var totalGross fixed.MicroUSD
	for i, c := range collaterals {
		if c.QuantityMicros < 0 || c.MarkPriceMicros < 0 {
			return nil, 0, 0, fmt.Errorf("%w: collateral %s has negative quantity or price", fixed.ErrNegativeInput, c.Asset)
		}
		gv, err := fixed.NotionalUSD(c.QuantityMicros, c.MarkPriceMicros)
		if err != nil {
			return nil, 0, 0, err
		}
		grossValues[i] = gv
		sum, err := fixed.CheckedAdd(int64(totalGross), int64(gv))
		if err != nil {
			return nil, 0, 0, err
		}
		totalGross = fixed.MicroUSD(sum)
	}

	valuations := make([]domain.CollateralValuation, 0, len(collaterals))
	var totalEffective fixed.MicroUSD

	for i, c := range collaterals {
		gv := grossValues[i]
		base := policy.BaseHaircutBps[c.Asset]
		if base == 0 {
			base = 3000 // Conservative fallback 30% for unknown assets
		}

		var depegBp, concBp, liqBp, wwrBp fixed.Bps

		// 1. Stablecoin depeg & single-issuer concentration surcharge.
		if c.Asset.IsStablecoin() {
			if c.PegDeviationBps > policy.DepegThresholdBps {
				excess := int64(c.PegDeviationBps - policy.DepegThresholdBps)
				depegBp = fixed.Bps(excess * policy.DepegSlopeMultiplier)
			}
			if totalGross > 0 && len(collaterals) > 1 {
				share, err := fixed.MulDiv(int64(gv), fixed.ScaleBps, int64(totalGross))
				if err != nil {
					return nil, 0, 0, err
				}
				if fixed.Bps(share) > policy.StableConcentrationCap {
					excessPct10 := (fixed.Bps(share) - policy.StableConcentrationCap) / 1000
					concBp = excessPct10 * policy.StableConcentrationStep
				}
			}
		}

		// 2. Liquidity / ADV impact surcharge.
		if c.AdvUSD > 0 && gv > 0 {
			advShare, err := fixed.MulDiv(int64(gv), fixed.ScaleBps, int64(c.AdvUSD))
			if err != nil {
				return nil, 0, 0, err
			}
			if fixed.Bps(advShare) > policy.LiquidityADVThresholdBp {
				excessAdv := fixed.Bps(advShare) - policy.LiquidityADVThresholdBp
				liqBp = fixed.ClampBps(excessAdv, 0, policy.LiquidityMaxSurchargeBp)
			}
		}

		// 3. Wrong-Way Risk (WWR): account is net long crypto beta AND posts volatile crypto collateral.
		if c.Asset.IsCryptoVolatile() && netCryptoDeltaUSD > 0 {
			// Scale WWR penalty linearly up to full CryptoWWRPenaltyBps when net long delta >= 50% of gross notional.
			ratioBps := int64(fixed.ScaleBps)
			if grossPositionNotionalUSD > 0 {
				r, err := fixed.MulDiv(int64(netCryptoDeltaUSD), fixed.ScaleBps, int64(grossPositionNotionalUSD))
				if err == nil {
					ratioBps = r * 2
					if ratioBps > fixed.ScaleBps {
						ratioBps = fixed.ScaleBps
					}
				}
			}
			wwrRaw, err := fixed.MulDiv(int64(policy.CryptoWWRPenaltyBps), ratioBps, fixed.ScaleBps)
			if err != nil {
				return nil, 0, 0, err
			}
			wwrBp = fixed.Bps(wwrRaw)
		}

		totalHc := fixed.ClampBps(base+depegBp+concBp+liqBp+wwrBp, 0, fixed.Bps(fixed.ScaleBps))
		keepBps := fixed.Bps(fixed.ScaleBps) - totalHc
		effVal, err := fixed.MulBps(gv, keepBps)
		if err != nil {
			return nil, 0, 0, err
		}

		valuations = append(valuations, domain.CollateralValuation{
			Asset:             c.Asset,
			GrossValueUSD:     gv,
			BaseHaircutBps:    base,
			DepegSurchargeBps: depegBp,
			ConcentrationBps:  concBp,
			LiquidityBps:      liqBp,
			WrongWayRiskBps:   wwrBp,
			TotalHaircutBps:   totalHc,
			EffectiveValueUSD: effVal,
		})

		sumEff, err := fixed.CheckedAdd(int64(totalEffective), int64(effVal))
		if err != nil {
			return nil, 0, 0, err
		}
		totalEffective = fixed.MicroUSD(sumEff)
	}

	return valuations, totalGross, totalEffective, nil
}
