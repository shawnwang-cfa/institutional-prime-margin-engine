package fixed

import (
	"errors"
	"math"
	"testing"
)

func TestMulDivLargeInstitutionalNotional(t *testing.T) {
	// $5 billion in micro-USD * 1250 bps (12.50%) should not overflow with 128-bit math.
	fiveBillion := USD(5_000_000_000)
	got, err := MulBps(fiveBillion, 1250)
	if err != nil {
		t.Fatalf("unexpected overflow: %v", err)
	}
	want := USD(625_000_000)
	if got != want {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestCheckedAddOverflow(t *testing.T) {
	_, err := CheckedAdd(math.MaxInt64, 1)
	if !errors.Is(err, ErrOverflow) {
		t.Fatalf("expected ErrOverflow, got %v", err)
	}
}

func TestNegativeMulDivAndFormatting(t *testing.T) {
	got, err := MulBps(USD(-1_000_000), 250)
	if err != nil {
		t.Fatal(err)
	}
	if got != USD(-25_000) {
		t.Fatalf("expected -25000 USD, got %v", got)
	}
	if got.String() != "-$25000.00" {
		t.Fatalf("unexpected string format: %s", got.String())
	}
}
