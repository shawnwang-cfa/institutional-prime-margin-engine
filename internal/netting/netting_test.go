package netting

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
)

func TestTriangleCycleEliminatesCompletely(t *testing.T) {
	obs := []Obligation{
		{From: "A", To: "B", Asset: "RLUSD", AmountMicro: fixed.USD(10_000_000)},
		{From: "B", To: "C", Asset: "RLUSD", AmountMicro: fixed.USD(10_000_000)},
		{From: "C", To: "A", Asset: "RLUSD", AmountMicro: fixed.USD(10_000_000)},
	}
	rep, err := Compress("RLUSD", obs)
	if err != nil {
		t.Fatalf("compress failed: %v", err)
	}
	if rep.CyclesEliminated != 1 {
		t.Fatalf("expected 1 cycle eliminated, got %d", rep.CyclesEliminated)
	}
	if rep.PostCycleVolumeUSD != 0 || rep.MultilateralVolUSD != 0 {
		t.Fatalf("expected zero residual volume, got %+v", rep)
	}
	if rep.VolumeCompressionBps != 10_000 || !rep.ConservationVerified {
		t.Fatalf("expected 100%% compression and conservation, got %+v", rep)
	}
}

func TestInstitutionalMultiVenueCompression(t *testing.T) {
	obs := []Obligation{
		{From: "MM_A", To: "CEX_1", Asset: "RLUSD", AmountMicro: fixed.USD(5_000_000)},
		{From: "CEX_1", To: "MM_B", Asset: "RLUSD", AmountMicro: fixed.USD(4_500_000)},
		{From: "MM_B", To: "MM_A", Asset: "RLUSD", AmountMicro: fixed.USD(4_000_000)},
		{From: "CEX_1", To: "MM_A", Asset: "RLUSD", AmountMicro: fixed.USD(2_000_000)},
		{From: "MM_A", To: "OTC_DESK", Asset: "RLUSD", AmountMicro: fixed.USD(3_000_000)},
		{From: "OTC_DESK", To: "CEX_1", Asset: "RLUSD", AmountMicro: fixed.USD(2_500_000)},
	}
	rep, err := Compress("RLUSD", obs)
	if err != nil {
		t.Fatalf("compress failed: %v", err)
	}
	if !rep.ConservationVerified {
		t.Fatalf("conservation invariant violated")
	}
	if rep.VolumeCompressionBps < 6000 {
		t.Fatalf("expected >= 60%% compression, got %d bps (gross=%v, postCycle=%v)", rep.VolumeCompressionBps, rep.GrossVolumeUSD, rep.PostCycleVolumeUSD)
	}
}

func TestPropertyBasedRandomGraphsConservation(t *testing.T) {
	rng := rand.New(rand.NewSource(20261228))
	for trial := 0; trial < 1000; trial++ {
		numNodes := 3 + rng.Intn(8)
		nodes := make([]string, numNodes)
		for i := range nodes {
			nodes[i] = fmt.Sprintf("P%d", i)
		}
		numEdges := 4 + rng.Intn(20)
		obs := make([]Obligation, 0, numEdges)
		for e := 0; e < numEdges; e++ {
			u := nodes[rng.Intn(numNodes)]
			v := nodes[rng.Intn(numNodes)]
			if u == v {
				continue
			}
			amt := fixed.USD(int64(1 + rng.Intn(500)))
			obs = append(obs, Obligation{From: u, To: v, Asset: "USDC", AmountMicro: amt})
		}
		rep, err := Compress("USDC", obs)
		if err != nil {
			t.Fatalf("trial %d failed: %v", trial, err)
		}
		if !rep.ConservationVerified {
			t.Fatalf("trial %d conservation failed", trial)
		}
		if rep.BilateralVolumeUSD > rep.GrossVolumeUSD {
			t.Fatalf("trial %d bilateral volume grew: %v > %v", trial, rep.BilateralVolumeUSD, rep.GrossVolumeUSD)
		}
		if rep.PostCycleVolumeUSD > rep.BilateralVolumeUSD {
			t.Fatalf("trial %d post-cycle volume grew: %v > %v", trial, rep.PostCycleVolumeUSD, rep.BilateralVolumeUSD)
		}
	}
}
