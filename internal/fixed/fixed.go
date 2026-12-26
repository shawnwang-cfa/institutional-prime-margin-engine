package fixed

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
)

const (
	// ScaleUSD represents $1.000000 in fixed-point integer micro-units.
	ScaleUSD int64 = 1_000_000
	// ScaleBps represents 100.00% (10,000 basis points).
	ScaleBps int64 = 10_000
)

var (
	ErrOverflow      = errors.New("fixed-point integer overflow")
	ErrNegativeInput = errors.New("unexpected negative fixed-point input")
)

// MicroUSD represents a USD amount scaled by 1e6.
type MicroUSD int64

// Bps represents basis points (1 bps = 0.01% = 1/10,000).
type Bps int64

// USD converts a whole dollar amount into MicroUSD safely.
func USD(dollars int64) MicroUSD {
	return MicroUSD(dollars * ScaleUSD)
}

// CheckedAdd adds two int64 values with overflow detection.
func CheckedAdd(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, fmt.Errorf("%w: %d + %d", ErrOverflow, a, b)
	}
	return a + b, nil
}

// CheckedSub subtracts b from a with overflow detection.
func CheckedSub(a, b int64) (int64, error) {
	if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) {
		return 0, fmt.Errorf("%w: %d - %d", ErrOverflow, a, b)
	}
	return a - b, nil
}

// MulDivRound computes floor-towards-zero (a * b) / denom using 128-bit intermediate
// precision so multi-billion-dollar institutional notionals never overflow int64.
func MulDiv(a, b, denom int64) (int64, error) {
	if denom == 0 {
		return 0, fmt.Errorf("%w: division by zero", ErrOverflow)
	}
	neg := (a < 0) != (b < 0) != (denom < 0)
	ua := absUint64(a)
	ub := absUint64(b)
	ud := absUint64(denom)

	hi, lo := bits.Mul64(ua, ub)
	if hi >= ud {
		return 0, fmt.Errorf("%w: (%d * %d) / %d exceeds int64 range", ErrOverflow, a, b, denom)
	}
	q, _ := bits.Div64(hi, lo, ud)
	if neg {
		if q > uint64(math.MaxInt64)+1 {
			return 0, fmt.Errorf("%w: negative result underflow", ErrOverflow)
		}
		if q == uint64(math.MaxInt64)+1 {
			return math.MinInt64, nil
		}
		return -int64(q), nil
	}
	if q > uint64(math.MaxInt64) {
		return 0, fmt.Errorf("%w: positive result overflow", ErrOverflow)
	}
	return int64(q), nil
}

// MulBps scales a MicroUSD amount by basis points using 128-bit intermediate math.
func MulBps(amount MicroUSD, bps Bps) (MicroUSD, error) {
	res, err := MulDiv(int64(amount), int64(bps), ScaleBps)
	return MicroUSD(res), err
}

// NotionalUSD computes signed notional value = (qtyMicros * priceMicros) / 1e6.
func NotionalUSD(qtyMicros int64, priceMicros MicroUSD) (MicroUSD, error) {
	res, err := MulDiv(qtyMicros, int64(priceMicros), ScaleUSD)
	return MicroUSD(res), err
}

func Abs(v MicroUSD) MicroUSD {
	if v < 0 {
		return -v
	}
	return v
}

func Max(a, b MicroUSD) MicroUSD {
	if a > b {
		return a
	}
	return b
}

func Min(a, b MicroUSD) MicroUSD {
	if a < b {
		return a
	}
	return b
}

func ClampBps(v, lo, hi Bps) Bps {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absUint64(v int64) uint64 {
	if v < 0 {
		return uint64(-(v + 1)) + 1
	}
	return uint64(v)
}

func (m MicroUSD) String() string {
	neg := m < 0
	abs := absUint64(int64(m))
	whole := abs / uint64(ScaleUSD)
	frac := (abs % uint64(ScaleUSD)) / 10_000 // cents
	if neg {
		return fmt.Sprintf("-$%d.%02d", whole, frac)
	}
	return fmt.Sprintf("$%d.%02d", whole, frac)
}
