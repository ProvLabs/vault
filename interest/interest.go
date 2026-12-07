package interest

import (
	"errors"
	"fmt"

	"github.com/provlabs/vault/utils"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	SecondsPerHour = 3_600
	SecondsPerDay  = 86_400
	SecondsPerYear = 31_536_000

	EulerPrecision = 17
)

// CalculateInterestEarnedDec computes the continuously compounded interest
// `P * e^(rt) - P` for a principal over a period, returning the untruncated decimal
// so callers can carry the sub-unit fraction across periods. It uses deterministic
// LegacyDec arithmetic with a Maclaurin-series e^x (`utils.ExpDec`).
func CalculateInterestEarnedDec(principal sdk.Coin, rate string, periodSeconds int64) (amount sdkmath.LegacyDec, err error) {
	// Recover any LegacyDec overflow panic so callers receive an error and skip the
	// vault instead of propagating the panic. This guard covers both the ExpDec
	// Maclaurin accumulator and the subsequent p.Mul(eRt) final-amount multiply,
	// neither of which has a SafeMul equivalent in LegacyDec.
	defer func() {
		if rec := recover(); rec != nil {
			amount = sdkmath.LegacyDec{}
			err = fmt.Errorf("interest calculation overflow (rate=%s, periodSeconds=%d): %v", rate, periodSeconds, rec)
		}
	}()

	r, err := sdkmath.LegacyNewDecFromStr(rate)
	if err != nil {
		return sdkmath.LegacyDec{}, fmt.Errorf("invalid rate string: %w", err)
	}

	if periodSeconds <= 0 {
		return sdkmath.LegacyDec{}, errors.New("periodSeconds must be positive")
	}

	// P = principal amount as a deterministic decimal
	p := sdkmath.LegacyNewDecFromInt(principal.Amount)

	// t = time in years, as a deterministic decimal
	t := sdkmath.LegacyNewDec(periodSeconds).QuoInt64(SecondsPerYear)

	// rt
	rt := r.Mul(t)

	// e_rt = e^(rt) using the deterministic Maclaurin series approximation
	eRt, err := utils.ExpDec(rt, EulerPrecision)
	if err != nil {
		return sdkmath.LegacyDec{}, fmt.Errorf("failed to compute e^(rt): %w", err)
	}

	// final amount A = P * e^(rt)
	finalAmount := p.Mul(eRt)

	// interest = A - P
	return finalAmount.Sub(p), nil
}

// CalculateAUMFeeDec computes the technology fee
// `(AUM * bips/10_000 * duration) / SecondsPerYear`, returning the untruncated decimal
// so callers can carry the sub-unit fraction across periods.
func CalculateAUMFeeDec(aum sdkmath.Int, bips uint32, duration int64) (fee sdkmath.LegacyDec, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			fee = sdkmath.LegacyDec{}
			err = fmt.Errorf("aum fee calculation overflow (aum=%s, bips=%d, duration=%d): %v", aum, bips, duration, rec)
		}
	}()

	if aum.IsNegative() {
		return sdkmath.LegacyDec{}, errors.New("aum cannot be negative")
	}
	if duration < 0 {
		return sdkmath.LegacyDec{}, errors.New("duration cannot be negative")
	}
	if duration == 0 || aum.IsZero() || bips == 0 {
		return sdkmath.LegacyZeroDec(), nil
	}

	rate := sdkmath.LegacyNewDec(int64(bips)).Quo(sdkmath.LegacyNewDec(10_000))

	// Fee = (AUM * rate * duration) / SecondsPerYear
	aumDec := sdkmath.LegacyNewDecFromInt(aum)

	durationDec := sdkmath.LegacyNewDec(duration)
	yearDec := sdkmath.LegacyNewDec(SecondsPerYear)

	return aumDec.Mul(rate).Mul(durationDec).Quo(yearDec), nil
}

// FoldRemainder adds the carried sub-unit remainder to a newly accrued decimal and splits
// the total into whole units to settle now and the fraction to carry forward. Truncation is
// toward zero, so the remainder keeps the combined sign and stays below one whole unit.
func FoldRemainder(accrued, carried sdkmath.LegacyDec) (sdkmath.Int, sdkmath.LegacyDec) {
	combined := accrued.Add(carried)
	whole := combined.TruncateInt()
	return whole, combined.Sub(sdkmath.LegacyNewDecFromInt(whole))
}
