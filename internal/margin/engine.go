package margin

import (
	"fmt"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

// Scenario defines a single stress point in the SPAN-inspired portfolio grid.
type Scenario struct {
	Name          string
	CryptoShockBp fixed.Bps // Applied to crypto SPOT/PERP legs
	FXShockBp     fixed.Bps // Applied to FX_FORWARD legs
}

// DefaultScenarioGrid provides a 9-point cross-asset price/vol stress matrix.
func DefaultScenarioGrid() []Scenario {
	return []Scenario{
		{Name: "CRASH_CRYPTO_-12PCT_FX_-3PCT", CryptoShockBp: -1200, FXShockBp: -300},
		{Name: "STRESS_CRYPTO_-12PCT_FX_+3PCT", CryptoShockBp: -1200, FXShockBp: 300},
		{Name: "DOWN_CRYPTO_-6PCT_FX_-1.5PCT", CryptoShockBp: -600, FXShockBp: -150},
		{Name: "DOWN_CRYPTO_-6PCT_FX_+1.5PCT", CryptoShockBp: -600, FXShockBp: 150},
		{Name: "FLAT_BASE", CryptoShockBp: 0, FXShockBp: 0},
		{Name: "UP_CRYPTO_+6PCT_FX_-1.5PCT", CryptoShockBp: 600, FXShockBp: -150},
		{Name: "UP_CRYPTO_+6PCT_FX_+1.5PCT", CryptoShockBp: 600, FXShockBp: 150},
		{Name: "RALLY_CRYPTO_+12PCT_FX_-3PCT", CryptoShockBp: 1200, FXShockBp: -300},
		{Name: "RALLY_CRYPTO_+12PCT_FX_+3PCT", CryptoShockBp: 1200, FXShockBp: 300},
	}
}

// Engine evaluates cross-margined portfolio Initial Margin (IM), Maintenance Margin (MM),
// capital efficiency vs isolated margin, and dynamic WWR-adjusted collateral equity.
type Engine struct {
	Scenarios        []Scenario
	HaircutPolicy    HaircutPolicy
	MaintenanceRatio fixed.Bps // e.g., 7500 = 75% of IM
	WarnThresholdBps fixed.Bps // e.g., 7500 = 75% utilization alerts before buffers tighten
}

func NewEngine() *Engine {
	return &Engine{
		Scenarios:        DefaultScenarioGrid(),
		HaircutPolicy:    DefaultHaircutPolicy(),
		MaintenanceRatio: 7500,
		WarnThresholdBps: 7500,
	}
}

// Evaluate computes the full deterministic margin snapshot for an account.
func (e *Engine) Evaluate(acct domain.Account) (domain.MarginResult, error) {
	var isolatedIM fixed.MicroUSD
	var grossPosNotional fixed.MicroUSD
	var netCryptoDelta fixed.MicroUSD

	// Track absolute gross notional per base asset for conservative basis-risk add-on on hedged legs.
	assetGross := make(map[domain.Asset]fixed.MicroUSD)
	assetNet := make(map[domain.Asset]fixed.MicroUSD)
	assetBasisRate := make(map[domain.Asset]fixed.Bps)

	notionals := make([]fixed.MicroUSD, len(acct.Positions))
	for i, p := range acct.Positions {
		if p.MarkPriceMicros < 0 {
			return domain.MarginResult{}, fmt.Errorf("%w: negative mark price on %s", fixed.ErrNegativeInput, p.Instrument.ID)
		}
		n, err := fixed.NotionalUSD(p.QuantityMicros, p.MarkPriceMicros)
		if err != nil {
			return domain.MarginResult{}, err
		}
		notionals[i] = n
		absN := fixed.Abs(n)

		sumGross, err := fixed.CheckedAdd(int64(grossPosNotional), int64(absN))
		if err != nil {
			return domain.MarginResult{}, err
		}
		grossPosNotional = fixed.MicroUSD(sumGross)

		legMarginRate := p.Instrument.BaseMarginBps
		if legMarginRate == 0 {
			if p.Instrument.Type == domain.InstrumentFXForward {
				legMarginRate = 300 // 3% default FX forward IM
			} else {
				legMarginRate = 1200 // 12% default crypto IM
			}
		}
		legIM, err := fixed.MulBps(absN, legMarginRate)
		if err != nil {
			return domain.MarginResult{}, err
		}
		sumIso, err := fixed.CheckedAdd(int64(isolatedIM), int64(legIM))
		if err != nil {
			return domain.MarginResult{}, err
		}
		isolatedIM = fixed.MicroUSD(sumIso)

		if p.Instrument.BaseAsset.IsCryptoVolatile() {
			sumDelta, err := fixed.CheckedAdd(int64(netCryptoDelta), int64(n))
			if err != nil {
				return domain.MarginResult{}, err
			}
			netCryptoDelta = fixed.MicroUSD(sumDelta)
		}

		assetGross[p.Instrument.BaseAsset] += absN
		assetNet[p.Instrument.BaseAsset] += n
		if p.Instrument.BasisAddOnBps > assetBasisRate[p.Instrument.BaseAsset] {
			assetBasisRate[p.Instrument.BaseAsset] = p.Instrument.BasisAddOnBps
		}
	}

	// Evaluate the 9-point cross-asset scenario grid.
	scenarioPnLs := make([]domain.ScenarioPnL, 0, len(e.Scenarios))
	var worstLoss fixed.MicroUSD
	worstName := "FLAT_BASE"

	for _, sc := range e.Scenarios {
		var pnl fixed.MicroUSD
		for i, p := range acct.Positions {
			shock := sc.CryptoShockBp
			if p.Instrument.Type == domain.InstrumentFXForward {
				shock = sc.FXShockBp
			}
			legPnL, err := fixed.MulBps(notionals[i], shock)
			if err != nil {
				return domain.MarginResult{}, err
			}
			sumPnL, err := fixed.CheckedAdd(int64(pnl), int64(legPnL))
			if err != nil {
				return domain.MarginResult{}, err
			}
			pnl = fixed.MicroUSD(sumPnL)
		}
		scenarioPnLs = append(scenarioPnLs, domain.ScenarioPnL{
			Name:          sc.Name,
			CryptoShockBp: sc.CryptoShockBp,
			FXShockBp:     sc.FXShockBp,
			PnLMicros:     pnl,
		})
		if pnl < 0 && -pnl > worstLoss {
			worstLoss = -pnl
			worstName = sc.Name
		}
	}

	// Basis-risk add-on on matched hedged volume so cross-margining never treats
	// Spot vs Perp (or cross-venue FX) hedges as zero-risk.
	var basisAddOn fixed.MicroUSD
	for asset, gross := range assetGross {
		netAbs := fixed.Abs(assetNet[asset])
		matched := gross - netAbs // 2x one-sided hedged notional
		if matched <= 0 {
			continue
		}
		oneSideHedge := matched / 2
		rate := assetBasisRate[asset]
		if rate == 0 {
			rate = 100 // 1.00% conservative default basis buffer
		}
		add, err := fixed.MulBps(oneSideHedge, rate)
		if err != nil {
			return domain.MarginResult{}, err
		}
		sumBasis, err := fixed.CheckedAdd(int64(basisAddOn), int64(add))
		if err != nil {
			return domain.MarginResult{}, err
		}
		basisAddOn = fixed.MicroUSD(sumBasis)
	}

	crossIMRaw, err := fixed.CheckedAdd(int64(worstLoss), int64(basisAddOn))
	if err != nil {
		return domain.MarginResult{}, err
	}
	crossIM := fixed.MicroUSD(crossIMRaw)

	mm, err := fixed.MulBps(crossIM, e.MaintenanceRatio)
	if err != nil {
		return domain.MarginResult{}, err
	}

	var capEffBps fixed.Bps
	if isolatedIM > 0 && crossIM <= isolatedIM {
		eff, err := fixed.MulDiv(int64(isolatedIM-crossIM), fixed.ScaleBps, int64(isolatedIM))
		if err != nil {
			return domain.MarginResult{}, err
		}
		capEffBps = fixed.Bps(eff)
	}

	// Dynamic collateral valuation with WWR tied to net crypto delta.
	collVals, grossColl, effColl, err := ValueCollateral(acct.Collaterals, netCryptoDelta, grossPosNotional, e.HaircutPolicy)
	if err != nil {
		return domain.MarginResult{}, err
	}

	excessRaw, err := fixed.CheckedSub(int64(effColl), int64(crossIM))
	if err != nil {
		return domain.MarginResult{}, err
	}
	excess := fixed.MicroUSD(excessRaw)

	var utilBps fixed.Bps
	if crossIM > 0 {
		if effColl <= 0 {
			utilBps = fixed.Bps(fixed.ScaleBps)
		} else {
			u, err := fixed.MulDiv(int64(crossIM), fixed.ScaleBps, int64(effColl))
			if err != nil {
				return domain.MarginResult{}, err
			}
			utilBps = fixed.Bps(u)
		}
	}

	status := domain.StatusOK
	if crossIM > 0 {
		switch {
		case effColl < mm:
			status = domain.StatusLiquidationMM
		case effColl < crossIM:
			status = domain.StatusBreachIM
		case utilBps >= e.WarnThresholdBps:
			status = domain.StatusWarn75Pct
		}
	}

	return domain.MarginResult{
		AccountID:              acct.ID,
		IsolatedIM:             isolatedIM,
		CrossScenarioLoss:      worstLoss,
		BasisRiskAddOn:         basisAddOn,
		CrossIM:                crossIM,
		MaintenanceMargin:      mm,
		CapitalEfficiencyBps:   capEffBps,
		GrossCollateralUSD:     grossColl,
		EffectiveCollateralUSD: effColl,
		ExcessEquityUSD:        excess,
		MarginUtilizationBps:   utilBps,
		Status:                 status,
		WorstScenario:          worstName,
		Scenarios:              scenarioPnLs,
		CollateralBreakdown:    collVals,
	}, nil
}
