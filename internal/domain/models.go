package domain

import "github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"

type Asset string

const (
	AssetRLUSD Asset = "RLUSD"
	AssetUSDC  Asset = "USDC"
	AssetUSTB  Asset = "USTB" // Tokenized short-duration US Treasury Bill
	AssetBTC   Asset = "BTC"
	AssetETH   Asset = "ETH"
	AssetEUR   Asset = "EUR"
	AssetCAD   Asset = "CAD"
)

func (a Asset) IsStablecoin() bool {
	return a == AssetRLUSD || a == AssetUSDC
}

func (a Asset) IsCryptoVolatile() bool {
	return a == AssetBTC || a == AssetETH
}

type InstrumentType string

const (
	InstrumentSpot      InstrumentType = "SPOT"
	InstrumentPerp      InstrumentType = "PERP"
	InstrumentFXForward InstrumentType = "FX_FORWARD"
)

// Instrument defines the risk parameters for a tradable leg.
type Instrument struct {
	ID            string         `json:"id"`
	Type          InstrumentType `json:"type"`
	BaseAsset     Asset          `json:"base_asset"`
	QuoteAsset    Asset          `json:"quote_asset"`
	BaseMarginBps fixed.Bps      `json:"base_margin_bps"` // Standalone margin rate in bps
	BasisAddOnBps fixed.Bps      `json:"basis_add_on_bps"`
	AdvUSD        fixed.MicroUSD `json:"adv_usd"`
}

// Position represents a signed holding (positive = long, negative = short).
type Position struct {
	Instrument      Instrument     `json:"instrument"`
	QuantityMicros  int64          `json:"quantity_micros"`
	MarkPriceMicros fixed.MicroUSD `json:"mark_price_micros"`
}

// Collateral represents posted margin collateral for a prime account.
type Collateral struct {
	Asset           Asset          `json:"asset"`
	QuantityMicros  int64          `json:"quantity_micros"`
	MarkPriceMicros fixed.MicroUSD `json:"mark_price_micros"`
	PegDeviationBps fixed.Bps      `json:"peg_deviation_bps"` // Relevant for stablecoins (e.g., 25 = 25 bps off $1.00)
	AdvUSD          fixed.MicroUSD `json:"adv_usd"`
}

// Account aggregates cross-margined positions and posted collateral.
type Account struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Positions   []Position   `json:"positions"`
	Collaterals []Collateral `json:"collaterals"`
}

type MarginStatus string

const (
	StatusOK            MarginStatus = "OK"
	StatusWarn75Pct     MarginStatus = "WARN_75PCT"
	StatusBreachIM      MarginStatus = "BREACH_IM"
	StatusLiquidationMM MarginStatus = "LIQUIDATION_MM"
)

type ScenarioPnL struct {
	Name          string         `json:"name"`
	CryptoShockBp fixed.Bps      `json:"crypto_shock_bps"`
	FXShockBp     fixed.Bps      `json:"fx_shock_bps"`
	PnLMicros     fixed.MicroUSD `json:"pnl_micros"`
}

type CollateralValuation struct {
	Asset                Asset          `json:"asset"`
	GrossValueUSD        fixed.MicroUSD `json:"gross_value_usd"`
	BaseHaircutBps       fixed.Bps      `json:"base_haircut_bps"`
	DepegSurchargeBps    fixed.Bps      `json:"depeg_surcharge_bps"`
	ConcentrationBps     fixed.Bps      `json:"concentration_bps"`
	LiquidityBps         fixed.Bps      `json:"liquidity_bps"`
	WrongWayRiskBps      fixed.Bps      `json:"wrong_way_risk_bps"`
	TotalHaircutBps      fixed.Bps      `json:"total_haircut_bps"`
	EffectiveValueUSD    fixed.MicroUSD `json:"effective_value_usd"`
}

type MarginResult struct {
	AccountID               string                `json:"account_id"`
	IsolatedIM              fixed.MicroUSD        `json:"isolated_im_usd"`
	CrossScenarioLoss       fixed.MicroUSD        `json:"cross_scenario_loss_usd"`
	BasisRiskAddOn          fixed.MicroUSD        `json:"basis_risk_add_on_usd"`
	CrossIM                 fixed.MicroUSD        `json:"cross_im_usd"`
	MaintenanceMargin       fixed.MicroUSD        `json:"maintenance_margin_usd"`
	CapitalEfficiencyBps    fixed.Bps             `json:"capital_efficiency_bps"`
	GrossCollateralUSD      fixed.MicroUSD        `json:"gross_collateral_usd"`
	EffectiveCollateralUSD  fixed.MicroUSD        `json:"effective_collateral_usd"`
	ExcessEquityUSD         fixed.MicroUSD        `json:"excess_equity_usd"`
	MarginUtilizationBps    fixed.Bps             `json:"margin_utilization_bps"`
	Status                  MarginStatus          `json:"status"`
	WorstScenario           string                `json:"worst_scenario"`
	Scenarios               []ScenarioPnL         `json:"scenarios"`
	CollateralBreakdown     []CollateralValuation `json:"collateral_breakdown"`
}
