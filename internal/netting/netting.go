package netting

import (
	"fmt"
	"sort"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

const CCPNodeID = "CCP_CLEARING"

// Obligation represents a directed gross payment obligation: From owes To AmountMicro.
type Obligation struct {
	From        string         `json:"from"`
	To          string         `json:"to"`
	Asset       string         `json:"asset"`
	AmountMicro fixed.MicroUSD `json:"amount_micros"`
}

// NettingReport captures compression metrics and exact conservation-of-value proof.
type NettingReport struct {
	Asset                string         `json:"asset"`
	GrossVolumeUSD       fixed.MicroUSD `json:"gross_volume_usd"`
	BilateralVolumeUSD   fixed.MicroUSD `json:"bilateral_volume_usd"`
	PostCycleVolumeUSD   fixed.MicroUSD `json:"post_cycle_volume_usd"`
	MultilateralVolUSD   fixed.MicroUSD `json:"multilateral_volume_usd"`
	GrossTxCount         int            `json:"gross_tx_count"`
	BilateralTxCount     int            `json:"bilateral_tx_count"`
	PostCycleTxCount     int            `json:"post_cycle_tx_count"`
	MultilateralTxCount  int            `json:"multilateral_tx_count"`
	CyclesEliminated     int            `json:"cycles_eliminated"`
	VolumeCompressionBps fixed.Bps      `json:"volume_compression_bps"`
	TxCompressionBps     fixed.Bps      `json:"tx_compression_bps"`
	ConservationVerified bool           `json:"conservation_verified"`
	BilateralEdges       []Obligation   `json:"bilateral_edges"`
	PostCycleEdges       []Obligation   `json:"post_cycle_edges"`
	CCPTransfers         []Obligation   `json:"ccp_transfers"`
}

// Compress executes a 3-stage deterministic settlement netting pipeline:
//  1. Bilateral pairwise folding (collapse A->B and B->A)
//  2. Directed debt-cycle elimination (zero-liquidity cycle canceling via DFS)
//  3. Multilateral CCP star netting (each participant settles once vs CCP)
func Compress(asset string, obligations []Obligation) (NettingReport, error) {
	if asset == "" {
		asset = "RLUSD"
	}
	filtered := make([]Obligation, 0, len(obligations))
	var grossVol fixed.MicroUSD
	for _, ob := range obligations {
		if ob.AmountMicro <= 0 || ob.From == ob.To {
			continue
		}
		if ob.Asset != "" && ob.Asset != asset {
			continue
		}
		ob.Asset = asset
		filtered = append(filtered, ob)
		sum, err := fixed.CheckedAdd(int64(grossVol), int64(ob.AmountMicro))
		if err != nil {
			return NettingReport{}, err
		}
		grossVol = fixed.MicroUSD(sum)
	}

	netBefore := computeNetPositions(filtered)

	// Stage 1: Bilateral pairwise folding.
	bilateral := foldBilateral(asset, filtered)
	bilatVol := sumVolume(bilateral)

	// Stage 2: Directed cycle canceling.
	postCycle, cyclesRemoved := eliminateCycles(asset, bilateral)
	postCycleVol := sumVolume(postCycle)

	// Stage 3: Multilateral CCP star netting.
	ccpTransfers := buildCCPTransfers(asset, netBefore)
	multiVol := sumVolume(ccpTransfers)

	// Strict conservation-of-value proof across all 3 stages.
	netBilat := computeNetPositions(bilateral)
	netCycle := computeNetPositions(postCycle)
	netCCP := computeNetPositions(ccpTransfers)
	conserved := netsEqual(netBefore, netBilat) &&
		netsEqual(netBefore, netCycle) &&
		netsEqual(netBefore, netCCP) &&
		netSumsToZero(netBefore)

	if !conserved {
		return NettingReport{}, fmt.Errorf("conservation-of-value invariant breached during netting")
	}

	var volCompBps, txCompBps fixed.Bps
	if grossVol > 0 {
		c, err := fixed.MulDiv(int64(grossVol-multiVol), fixed.ScaleBps, int64(grossVol))
		if err != nil {
			return NettingReport{}, err
		}
		volCompBps = fixed.Bps(c)
	}
	if len(filtered) > 0 {
		t, err := fixed.MulDiv(int64(len(filtered)-len(ccpTransfers)), fixed.ScaleBps, int64(len(filtered)))
		if err != nil {
			return NettingReport{}, err
		}
		txCompBps = fixed.Bps(t)
	}

	return NettingReport{
		Asset:                asset,
		GrossVolumeUSD:       grossVol,
		BilateralVolumeUSD:   bilatVol,
		PostCycleVolumeUSD:   postCycleVol,
		MultilateralVolUSD:   multiVol,
		GrossTxCount:         len(filtered),
		BilateralTxCount:     len(bilateral),
		PostCycleTxCount:     len(postCycle),
		MultilateralTxCount:  len(ccpTransfers),
		CyclesEliminated:     cyclesRemoved,
		VolumeCompressionBps: volCompBps,
		TxCompressionBps:     txCompBps,
		ConservationVerified: conserved,
		BilateralEdges:       bilateral,
		PostCycleEdges:       postCycle,
		CCPTransfers:         ccpTransfers,
	}, nil
}

func foldBilateral(asset string, obs []Obligation) []Obligation {
	type pair struct{ a, b string }
	netPair := make(map[pair]fixed.MicroUSD)
	for _, ob := range obs {
		if ob.From < ob.To {
			netPair[pair{ob.From, ob.To}] += ob.AmountMicro
		} else {
			netPair[pair{ob.To, ob.From}] -= ob.AmountMicro
		}
	}
	edges := make([]Obligation, 0, len(netPair))
	for p, amt := range netPair {
		if amt > 0 {
			edges = append(edges, Obligation{From: p.a, To: p.b, Asset: asset, AmountMicro: amt})
		} else if amt < 0 {
			edges = append(edges, Obligation{From: p.b, To: p.a, Asset: asset, AmountMicro: -amt})
		}
	}
	sortObligations(edges)
	return edges
}

func eliminateCycles(asset string, input []Obligation) ([]Obligation, int) {
	adj := make(map[string]map[string]fixed.MicroUSD)
	for _, ob := range input {
		if adj[ob.From] == nil {
			adj[ob.From] = make(map[string]fixed.MicroUSD)
		}
		adj[ob.From][ob.To] += ob.AmountMicro
	}

	cycles := 0
	for {
		cycle := findDirectedCycle(adj)
		if len(cycle) == 0 {
			break
		}
		// Find bottleneck edge along the directed cycle.
		minAmt := adj[cycle[0]][cycle[1]]
		for i := 1; i < len(cycle)-1; i++ {
			amt := adj[cycle[i]][cycle[i+1]]
			if amt < minAmt {
				minAmt = amt
			}
		}
		// Cancel bottleneck amount around the entire cycle using zero external liquidity.
		for i := 0; i < len(cycle)-1; i++ {
			u, v := cycle[i], cycle[i+1]
			adj[u][v] -= minAmt
			if adj[u][v] <= 0 {
				delete(adj[u], v)
			}
		}
		cycles++
	}

	edges := make([]Obligation, 0)
	for u, nbrs := range adj {
		for v, amt := range nbrs {
			if amt > 0 {
				edges = append(edges, Obligation{From: u, To: v, Asset: asset, AmountMicro: amt})
			}
		}
	}
	sortObligations(edges)
	return edges, cycles
}

func findDirectedCycle(adj map[string]map[string]fixed.MicroUSD) []string {
	nodes := make([]string, 0, len(adj))
	for u := range adj {
		if len(adj[u]) > 0 {
			nodes = append(nodes, u)
		}
	}
	sort.Strings(nodes)

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(nodes))
	stack := make([]string, 0)
	posInStack := make(map[string]int)

	var dfs func(u string) []string
	dfs = func(u string) []string {
		state[u] = visiting
		posInStack[u] = len(stack)
		stack = append(stack, u)

		nbrs := make([]string, 0, len(adj[u]))
		for v, amt := range adj[u] {
			if amt > 0 {
				nbrs = append(nbrs, v)
			}
		}
		sort.Strings(nbrs)

		for _, v := range nbrs {
			if state[v] == visiting {
				start := posInStack[v]
				cyc := make([]string, 0, len(stack)-start+1)
				cyc = append(cyc, stack[start:]...)
				cyc = append(cyc, v)
				return cyc
			}
			if state[v] == unvisited {
				if cyc := dfs(v); len(cyc) > 0 {
					return cyc
				}
			}
		}

		stack = stack[:len(stack)-1]
		delete(posInStack, u)
		state[u] = visited
		return nil
	}

	for _, u := range nodes {
		if state[u] == unvisited {
			if cyc := dfs(u); len(cyc) > 0 {
				return cyc
			}
		}
	}
	return nil
}

func buildCCPTransfers(asset string, netPos map[string]fixed.MicroUSD) []Obligation {
	nodes := make([]string, 0, len(netPos))
	for id := range netPos {
		nodes = append(nodes, id)
	}
	sort.Strings(nodes)

	transfers := make([]Obligation, 0)
	for _, id := range nodes {
		net := netPos[id]
		if net < 0 {
			// Net debtor pays CCP.
			transfers = append(transfers, Obligation{From: id, To: CCPNodeID, Asset: asset, AmountMicro: -net})
		} else if net > 0 {
			// CCP pays net creditor.
			transfers = append(transfers, Obligation{From: CCPNodeID, To: id, Asset: asset, AmountMicro: net})
		}
	}
	return transfers
}

// computeNetPositions returns net receivable (+) or net payable (-) for each non-CCP node.
func computeNetPositions(obs []Obligation) map[string]fixed.MicroUSD {
	net := make(map[string]fixed.MicroUSD)
	for _, ob := range obs {
		if ob.From != CCPNodeID {
			net[ob.From] -= ob.AmountMicro
		}
		if ob.To != CCPNodeID {
			net[ob.To] += ob.AmountMicro
		}
	}
	return net
}

func netsEqual(a, b map[string]fixed.MicroUSD) bool {
	seen := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
	}
	for k := range b {
		seen[k] = struct{}{}
	}
	for k := range seen {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

func netSumsToZero(net map[string]fixed.MicroUSD) bool {
	var total fixed.MicroUSD
	for _, v := range net {
		total += v
	}
	return total == 0
}

func sumVolume(obs []Obligation) fixed.MicroUSD {
	var total fixed.MicroUSD
	for _, ob := range obs {
		total += ob.AmountMicro
	}
	return total
}

func sortObligations(obs []Obligation) {
	sort.Slice(obs, func(i, j int) bool {
		if obs[i].From != obs[j].From {
			return obs[i].From < obs[j].From
		}
		return obs[i].To < obs[j].To
	})
}
