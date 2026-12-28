package waterfall

import (
	"fmt"
	"sort"
	"time"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/margin"
)

// Clock abstracts time so unit tests can simulate multi-hour SLA grace periods instantaneously.
type Clock interface {
	Now() time.Time
}

type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now().UTC() }

type FakeClock struct {
	Current time.Time
}

func (f *FakeClock) Now() time.Time         { return f.Current }
func (f *FakeClock) Advance(d time.Duration) { f.Current = f.Current.Add(d) }

type State string

const (
	StateHealthy               State = "HEALTHY"
	StateWarn75Pct             State = "WARN_75PCT"
	StateMarginCallGrace       State = "MARGIN_CALL_GRACE"
	StateDeleveraging          State = "DELEVERAGING"
	StateCured                 State = "CURED"
	StateDefaultFundAbsorption State = "DEFAULT_FUND_ABSORPTION"
)

// AuditEvent provides an immutable compliance/ops trail for every state transition and slice.
type AuditEvent struct {
	Timestamp       time.Time      `json:"timestamp"`
	AccountID       string         `json:"account_id"`
	FromState       State          `json:"from_state"`
	ToState         State          `json:"to_state"`
	Action          string         `json:"action"`
	Detail          string         `json:"detail"`
	IMBefore        fixed.MicroUSD `json:"im_before_usd"`
	IMAfter         fixed.MicroUSD `json:"im_after_usd"`
	CollateralAfter fixed.MicroUSD `json:"collateral_after_usd"`
}

// LiquidationSlice records one partial position unwind chosen by the liquidity-aware sorter.
type LiquidationSlice struct {
	InstrumentID    string         `json:"instrument_id"`
	ReducedQtyMicro int64          `json:"reduced_qty_micros"`
	NotionalUSD     fixed.MicroUSD `json:"notional_usd"`
	SlippageCostUSD fixed.MicroUSD `json:"slippage_cost_usd"`
	IMReleasedUSD   fixed.MicroUSD `json:"im_released_usd"`
}

// AccountCase tracks the deterministic FSM state for one prime account.
type AccountCase struct {
	Account            domain.Account
	State              State
	GraceDeadline      time.Time
	DefaultFundUsedUSD fixed.MicroUSD
	Slices             []LiquidationSlice
	Events             []AuditEvent
}

// Engine executes clock-injected Margin Call SLAs, instant RLUSD cures, and
// liquidity-aware partial deleveraging waterfalls.
type Engine struct {
	MarginEngine *margin.Engine
	Clock        Clock
	GracePeriod  time.Duration
	SlicePctBps  fixed.Bps // Fraction of a leg unwound per step (e.g., 2500 = 25%)
}

func NewEngine(clock Clock, gracePeriod time.Duration) *Engine {
	if clock == nil {
		clock = SystemClock{}
	}
	if gracePeriod <= 0 {
		gracePeriod = 4 * time.Hour
	}
	return &Engine{
		MarginEngine: margin.NewEngine(),
		Clock:        clock,
		GracePeriod:  gracePeriod,
		SlicePctBps:  2500,
	}
}

func (e *Engine) NewCase(acct domain.Account) *AccountCase {
	return &AccountCase{
		Account: acct,
		State:   StateHealthy,
	}
}

// Step evaluates current margin health and advances the FSM deterministically.
func (e *Engine) Step(c *AccountCase) (domain.MarginResult, error) {
	now := e.Clock.Now()
	res, err := e.MarginEngine.Evaluate(c.Account)
	if err != nil {
		return domain.MarginResult{}, err
	}

	switch res.Status {
	case domain.StatusOK:
		if c.State != StateHealthy && c.State != StateCured {
			e.record(c, now, StateCured, "RISK_RESTORED", "effective collateral restored within IM limits", res.CrossIM, res.CrossIM, res.EffectiveCollateralUSD)
			c.GraceDeadline = time.Time{}
		} else {
			c.State = StateHealthy
		}

	case domain.StatusWarn75Pct:
		if c.State != StateWarn75Pct {
			e.record(c, now, StateWarn75Pct, "PRE_BREACH_ALERT", fmt.Sprintf("utilization %d bps >= 7500 bps", res.MarginUtilizationBps), res.CrossIM, res.CrossIM, res.EffectiveCollateralUSD)
		}

	case domain.StatusBreachIM:
		// Enter 4h SLA Margin Call grace period before forced deleveraging.
		if c.GraceDeadline.IsZero() {
			c.GraceDeadline = now.Add(e.GracePeriod)
			e.record(c, now, StateMarginCallGrace, "ISSUE_MARGIN_CALL", fmt.Sprintf("margin call issued; cure deadline %s", c.GraceDeadline.Format(time.RFC3339)), res.CrossIM, res.CrossIM, res.EffectiveCollateralUSD)
			return res, nil
		}
		if now.Before(c.GraceDeadline) {
			return res, nil
		}
		return e.executeDeleveraging(c, now, res)

	case domain.StatusLiquidationMM:
		// Maintenance margin breach skips grace period and triggers immediate deleveraging.
		return e.executeDeleveraging(c, now, res)
	}

	return res, nil
}

// CureWithCollateral posts additional eligible collateral (e.g., RLUSD/USDC instant cure).
func (e *Engine) CureWithCollateral(c *AccountCase, asset domain.Asset, qtyMicros int64, markPrice fixed.MicroUSD) (domain.MarginResult, error) {
	found := false
	for i := range c.Account.Collaterals {
		if c.Account.Collaterals[i].Asset == asset {
			c.Account.Collaterals[i].QuantityMicros += qtyMicros
			c.Account.Collaterals[i].MarkPriceMicros = markPrice
			found = true
			break
		}
	}
	if !found {
		c.Account.Collaterals = append(c.Account.Collaterals, domain.Collateral{
			Asset:           asset,
			QuantityMicros:  qtyMicros,
			MarkPriceMicros: markPrice,
		})
	}
	res, err := e.MarginEngine.Evaluate(c.Account)
	if err != nil {
		return domain.MarginResult{}, err
	}
	if res.EffectiveCollateralUSD >= res.CrossIM {
		c.GraceDeadline = time.Time{}
		e.record(c, e.Clock.Now(), StateCured, "INSTANT_COLLATERAL_CURE", fmt.Sprintf("cured with %s collateral top-up", asset), res.CrossIM, res.CrossIM, res.EffectiveCollateralUSD)
	}
	return res, nil
}

// executeDeleveraging ranks legs by highest IM released per dollar of estimated slippage
// and unwinds slices sequentially until EffectiveCollateral >= CrossIM or all legs close.
func (e *Engine) executeDeleveraging(c *AccountCase, now time.Time, startRes domain.MarginResult) (domain.MarginResult, error) {
	curRes := startRes
	e.record(c, now, StateDeleveraging, "START_DELEVERAGING", "grace period expired or MM breached; beginning liquidity-aware slice unwind", curRes.CrossIM, curRes.CrossIM, curRes.EffectiveCollateralUSD)

	const maxSteps = 32
	for step := 0; step < maxSteps; step++ {
		if curRes.EffectiveCollateralUSD >= curRes.CrossIM {
			e.record(c, now, StateCured, "DELEVERAGING_COMPLETE", "account returned above initial margin", startRes.CrossIM, curRes.CrossIM, curRes.EffectiveCollateralUSD)
			c.GraceDeadline = time.Time{}
			return curRes, nil
		}
		if len(c.Account.Positions) == 0 {
			break
		}

		bestIdx, estSlipBps := e.pickMostEfficientLeg(c.Account, curRes.CrossIM)
		if bestIdx < 0 {
			break
		}

		pos := &c.Account.Positions[bestIdx]
		reduceQty := pos.QuantityMicros * int64(e.SlicePctBps) / fixed.ScaleBps
		if reduceQty == 0 || fixed.Abs(fixed.MicroUSD(pos.QuantityMicros)) <= fixed.MicroUSD(fixed.ScaleUSD) {
			reduceQty = pos.QuantityMicros
		}

		sliceNotional, err := fixed.NotionalUSD(reduceQty, pos.MarkPriceMicros)
		if err != nil {
			return domain.MarginResult{}, err
		}
		absSliceNotional := fixed.Abs(sliceNotional)
		slipCost, err := fixed.MulBps(absSliceNotional, estSlipBps)
		if err != nil {
			return domain.MarginResult{}, err
		}

		imBefore := curRes.CrossIM
		instID := pos.Instrument.ID
		pos.QuantityMicros -= reduceQty
		if pos.QuantityMicros == 0 {
			c.Account.Positions = append(c.Account.Positions[:bestIdx], c.Account.Positions[bestIdx+1:]...)
		}

		// Deduct estimated liquidation slippage from primary stablecoin collateral if available.
		deductSlippage(&c.Account, slipCost)

		nextRes, err := e.MarginEngine.Evaluate(c.Account)
		if err != nil {
			return domain.MarginResult{}, err
		}
		imReleased := imBefore - nextRes.CrossIM
		c.Slices = append(c.Slices, LiquidationSlice{
			InstrumentID:    instID,
			ReducedQtyMicro: reduceQty,
			NotionalUSD:     absSliceNotional,
			SlippageCostUSD: slipCost,
			IMReleasedUSD:   imReleased,
		})
		e.record(c, now, StateDeleveraging, "EXECUTE_SLICE", fmt.Sprintf("unwound %s slice (%s notional, %s slippage)", instID, absSliceNotional, slipCost), imBefore, nextRes.CrossIM, nextRes.EffectiveCollateralUSD)
		curRes = nextRes
	}

	// If underwater after exhausting all positions, route residual deficit to the Default Fund.
	if curRes.EffectiveCollateralUSD < 0 {
		deficit := -curRes.EffectiveCollateralUSD
		c.DefaultFundUsedUSD += deficit
		e.record(c, now, StateDefaultFundAbsorption, "DEFAULT_FUND_ABSORB", fmt.Sprintf("residual deficit %s absorbed by default fund", deficit), startRes.CrossIM, curRes.CrossIM, curRes.EffectiveCollateralUSD)
	}
	return curRes, nil
}

func (e *Engine) pickMostEfficientLeg(acct domain.Account, currentIM fixed.MicroUSD) (int, fixed.Bps) {
	type candidate struct {
		idx        int
		efficiency int64
		slipBps    fixed.Bps
	}
	cands := make([]candidate, 0, len(acct.Positions))
	for i, p := range acct.Positions {
		// Higher ADV = lower slippage cost (5 bps for deep books, 45 bps for thin books).
		slipBps := fixed.Bps(10)
		if p.Instrument.Type == domain.InstrumentFXForward {
			slipBps = 5
		}
		if p.Instrument.AdvUSD > 0 && p.Instrument.AdvUSD < fixed.USD(50_000_000) {
			slipBps = 45
		}

		cloned := acct
		cloned.Positions = append([]domain.Position(nil), acct.Positions...)
		reduceQty := p.QuantityMicros * int64(e.SlicePctBps) / fixed.ScaleBps
		if reduceQty == 0 {
			reduceQty = p.QuantityMicros
		}
		cloned.Positions[i].QuantityMicros -= reduceQty
		if cloned.Positions[i].QuantityMicros == 0 {
			cloned.Positions = append(cloned.Positions[:i], cloned.Positions[i+1:]...)
		}
		res, err := e.MarginEngine.Evaluate(cloned)
		if err != nil {
			continue
		}
		imReleased := int64(currentIM - res.CrossIM)
		eff := imReleased / int64(slipBps)
		cands = append(cands, candidate{idx: i, efficiency: eff, slipBps: slipBps})
	}
	if len(cands) == 0 {
		return -1, 0
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].efficiency != cands[j].efficiency {
			return cands[i].efficiency > cands[j].efficiency
		}
		return cands[i].idx < cands[j].idx
	})
	return cands[0].idx, cands[0].slipBps
}

func deductSlippage(acct *domain.Account, slip fixed.MicroUSD) {
	if slip <= 0 || len(acct.Collaterals) == 0 {
		return
	}
	acct.Collaterals[0].QuantityMicros -= int64(slip)
}

func (e *Engine) record(
	c *AccountCase,
	ts time.Time,
	to State,
	action, detail string,
	imBefore, imAfter, collAfter fixed.MicroUSD,
) {
	ev := AuditEvent{
		Timestamp:       ts,
		AccountID:       c.Account.ID,
		FromState:       c.State,
		ToState:         to,
		Action:          action,
		Detail:          detail,
		IMBefore:        imBefore,
		IMAfter:         imAfter,
		CollateralAfter: collAfter,
	}
	c.State = to
	c.Events = append(c.Events, ev)
}
