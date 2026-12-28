package gatekeeper

import (
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"sync/atomic"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/margin"
)

const DefaultShardCount = 64

var (
	ErrAccountNotFound = errors.New("account not found")
	ErrAccountExists   = errors.New("account already exists")
	ErrInvalidOrder    = errors.New("order quantity must be non-zero and price positive")
)

type DecisionCode string

const (
	DecisionAllow             DecisionCode = "ALLOW"
	DecisionAllowWarn75Pct    DecisionCode = "ALLOW_WARN_75PCT"
	DecisionAllowReduceOnly   DecisionCode = "ALLOW_REDUCE_ONLY"
	DecisionRejectIMBreach    DecisionCode = "HARD_REJECT_NEW_RISK"
	DecisionRejectLiquidation DecisionCode = "REJECT_LIQUIDATION_LOCK"
)

// PreTradeOrderRequest describes an incremental order leg evaluated before execution.
type PreTradeOrderRequest struct {
	OrderID         string            `json:"order_id"`
	AccountID       string            `json:"account_id"`
	Instrument      domain.Instrument `json:"instrument"`
	DeltaQtyMicros  int64             `json:"delta_qty_micros"`  // Signed: + buy, - sell
	MarkPriceMicros fixed.MicroUSD    `json:"mark_price_micros"`
	ReduceOnly      bool              `json:"reduce_only"`
	Commit          bool              `json:"commit"` // When true, atomically persist approved position delta
}

// PreTradeDecision captures the deterministic admission verdict and before/after IM snapshots.
type PreTradeDecision struct {
	OrderID             string              `json:"order_id"`
	AccountID           string              `json:"account_id"`
	Allowed             bool                `json:"allowed"`
	Code                DecisionCode        `json:"code"`
	Reason              string              `json:"reason"`
	BeforeIM            fixed.MicroUSD      `json:"before_im_usd"`
	AfterIM             fixed.MicroUSD      `json:"after_im_usd"`
	DeltaIM             fixed.MicroUSD      `json:"delta_im_usd"`
	BeforeUtilBps       fixed.Bps           `json:"before_utilization_bps"`
	AfterUtilBps        fixed.Bps           `json:"after_utilization_bps"`
	AfterStatus         domain.MarginStatus `json:"after_status"`
	EffectiveCollateral fixed.MicroUSD      `json:"effective_collateral_usd"`
}

// Stats exposes lock-free atomic counters for Prometheus scraping.
type Stats struct {
	AccountsTotal     int64
	AllowedTotal      int64
	RejectedTotal     int64
	ReduceOnlyAllowed int64
	Warn75PctTotal    int64
}

type accountShard struct {
	mu       sync.RWMutex
	accounts map[string]domain.Account
}

// Gatekeeper performs sharded, per-account Copy-on-Write pre-trade margin checks.
// Orders for distinct accounts never contend on a global mutex.
type Gatekeeper struct {
	engine *margin.Engine
	shards []accountShard

	accountsCount     atomic.Int64
	allowedTotal      atomic.Int64
	rejectedTotal     atomic.Int64
	reduceOnlyAllowed atomic.Int64
	warn75PctTotal    atomic.Int64
}

func NewGatekeeper(engine *margin.Engine, shardCount int) *Gatekeeper {
	if engine == nil {
		engine = margin.NewEngine()
	}
	if shardCount <= 0 {
		shardCount = DefaultShardCount
	}
	shards := make([]accountShard, shardCount)
	for i := range shards {
		shards[i].accounts = make(map[string]domain.Account)
	}
	return &Gatekeeper{
		engine: engine,
		shards: shards,
	}
}

func (g *Gatekeeper) shardFor(accountID string) *accountShard {
	h := fnv.New32a()
	_, _ = h.Write([]byte(accountID))
	idx := h.Sum32() % uint32(len(g.shards))
	return &g.shards[idx]
}

// UpsertAccount stores or replaces an account snapshot atomically within its shard.
func (g *Gatekeeper) UpsertAccount(acct domain.Account) {
	sh := g.shardFor(acct.ID)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if _, existed := sh.accounts[acct.ID]; !existed {
		g.accountsCount.Add(1)
	}
	sh.accounts[acct.ID] = cloneAccount(acct)
}

// MarginSnapshot computes the live margin report for an account under a read lock.
func (g *Gatekeeper) MarginSnapshot(accountID string) (domain.MarginResult, error) {
	sh := g.shardFor(accountID)
	sh.mu.RLock()
	acct, ok := sh.accounts[accountID]
	if ok {
		acct = cloneAccount(acct)
	}
	sh.mu.RUnlock()
	if !ok {
		return domain.MarginResult{}, ErrAccountNotFound
	}
	return g.engine.Evaluate(acct)
}

// CheckOrder runs a Copy-on-Write what-if margin evaluation and enforces the 4-tier
// admission policy (including Reduce-Only risk-reducing bypass during IM/MM breaches).
func (g *Gatekeeper) CheckOrder(req PreTradeOrderRequest) (PreTradeDecision, error) {
	if req.DeltaQtyMicros == 0 || req.MarkPriceMicros <= 0 {
		return PreTradeDecision{}, ErrInvalidOrder
	}

	sh := g.shardFor(req.AccountID)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	acct, ok := sh.accounts[req.AccountID]
	if !ok {
		return PreTradeDecision{}, ErrAccountNotFound
	}

	before, err := g.engine.Evaluate(acct)
	if err != nil {
		return PreTradeDecision{}, err
	}

	candidate := cloneAccount(acct)
	applyOrderDelta(&candidate, req.Instrument, req.DeltaQtyMicros, req.MarkPriceMicros)

	after, err := g.engine.Evaluate(candidate)
	if err != nil {
		return PreTradeDecision{}, err
	}

	deltaIM := after.CrossIM - before.CrossIM
	reducesRisk := after.CrossIM < before.CrossIM || after.ExcessEquityUSD > before.ExcessEquityUSD

	decision := PreTradeDecision{
		OrderID:             req.OrderID,
		AccountID:           req.AccountID,
		BeforeIM:            before.CrossIM,
		AfterIM:             after.CrossIM,
		DeltaIM:             deltaIM,
		BeforeUtilBps:       before.MarginUtilizationBps,
		AfterUtilBps:        after.MarginUtilizationBps,
		AfterStatus:         after.Status,
		EffectiveCollateral: after.EffectiveCollateralUSD,
	}

	switch {
	// If the post-trade account is in MM liquidation territory, only strictly risk-reducing orders pass.
	case after.Status == domain.StatusLiquidationMM:
		if reducesRisk {
			decision.Allowed = true
			decision.Code = DecisionAllowReduceOnly
			decision.Reason = fmt.Sprintf("reduce-only order lowers IM from %s to %s during liquidation lock", before.CrossIM, after.CrossIM)
			g.reduceOnlyAllowed.Add(1)
			g.allowedTotal.Add(1)
		} else {
			decision.Allowed = false
			decision.Code = DecisionRejectLiquidation
			decision.Reason = fmt.Sprintf("account below maintenance margin (%s < %s); only risk-reducing orders permitted", after.EffectiveCollateralUSD, after.MaintenanceMargin)
			g.rejectedTotal.Add(1)
		}

	// If post-trade account breaches IM (or was already breached and order increases risk), reject new risk.
	case after.Status == domain.StatusBreachIM:
		if reducesRisk {
			decision.Allowed = true
			decision.Code = DecisionAllowReduceOnly
			decision.Reason = fmt.Sprintf("reduce-only order improves risk (IM %s -> %s) while above 100%% utilization", before.CrossIM, after.CrossIM)
			g.reduceOnlyAllowed.Add(1)
			g.allowedTotal.Add(1)
		} else {
			decision.Allowed = false
			decision.Code = DecisionRejectIMBreach
			decision.Reason = fmt.Sprintf("post-trade IM %s exceeds effective collateral %s", after.CrossIM, after.EffectiveCollateralUSD)
			g.rejectedTotal.Add(1)
		}

	// Reject explicit Reduce-Only flags that would actually increase IM.
	case req.ReduceOnly && !reducesRisk:
		decision.Allowed = false
		decision.Code = DecisionRejectIMBreach
		decision.Reason = fmt.Sprintf("order flagged reduce_only but increases IM (%s -> %s)", before.CrossIM, after.CrossIM)
		g.rejectedTotal.Add(1)

	case after.Status == domain.StatusWarn75Pct:
		decision.Allowed = true
		decision.Code = DecisionAllowWarn75Pct
		decision.Reason = fmt.Sprintf("order approved with pre-breach warning: utilization %d bps >= 7500 bps", after.MarginUtilizationBps)
		g.warn75PctTotal.Add(1)
		g.allowedTotal.Add(1)

	default:
		decision.Allowed = true
		decision.Code = DecisionAllow
		decision.Reason = "order approved within margin limits"
		g.allowedTotal.Add(1)
	}

	if decision.Allowed && req.Commit {
		sh.accounts[req.AccountID] = candidate
	}
	return decision, nil
}

func (g *Gatekeeper) GetStats() Stats {
	return Stats{
		AccountsTotal:     g.accountsCount.Load(),
		AllowedTotal:      g.allowedTotal.Load(),
		RejectedTotal:     g.rejectedTotal.Load(),
		ReduceOnlyAllowed: g.reduceOnlyAllowed.Load(),
		Warn75PctTotal:    g.warn75PctTotal.Load(),
	}
}

func applyOrderDelta(acct *domain.Account, inst domain.Instrument, deltaQty int64, markPrice fixed.MicroUSD) {
	for i := range acct.Positions {
		if acct.Positions[i].Instrument.ID == inst.ID {
			acct.Positions[i].QuantityMicros += deltaQty
			acct.Positions[i].MarkPriceMicros = markPrice
			if acct.Positions[i].QuantityMicros == 0 {
				acct.Positions = append(acct.Positions[:i], acct.Positions[i+1:]...)
			}
			return
		}
	}
	acct.Positions = append(acct.Positions, domain.Position{
		Instrument:      inst,
		QuantityMicros:  deltaQty,
		MarkPriceMicros: markPrice,
	})
}

func cloneAccount(src domain.Account) domain.Account {
	out := domain.Account{
		ID:          src.ID,
		Name:        src.Name,
		Positions:   make([]domain.Position, len(src.Positions)),
		Collaterals: make([]domain.Collateral, len(src.Collaterals)),
	}
	copy(out.Positions, src.Positions)
	copy(out.Collaterals, src.Collaterals)
	return out
}
