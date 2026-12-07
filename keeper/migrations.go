package keeper

import (
	"errors"
	"fmt"

	"github.com/provlabs/vault/types"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// migrateLegacySwapLimits rewrites every stored swap limit that is not a plain decimal literal
// in canonical base-10, at the value the base-detecting math.NewIntFromString gave it. A vault
// it cannot convert or persist is logged and skipped. Idempotent.
//
// A min and max pair that the base-10 reading of a leading-zero limit would invert is stored
// at the values math.NewIntFromString gave both, so every limit pair valid before stays valid.
func (k Keeper) migrateLegacySwapLimits(ctx sdk.Context) {
	for _, acc := range k.AuthKeeper.GetAllAccounts(ctx) {
		vault, ok := acc.(*types.VaultAccount)
		if !ok {
			continue
		}

		changed, err := normalizeLegacySwapLimits(vault)
		if err != nil {
			k.getLogger(ctx).Error("skipping swap limit normalization for vault with an unreadable limit",
				"vault", vault.Address,
				"err", err,
			)
			continue
		}
		if !changed {
			continue
		}

		if err := k.SetVaultAccount(ctx, vault); err != nil {
			k.getLogger(ctx).Error("skipping swap limit normalization for vault that fails current validation",
				"vault", vault.Address,
				"err", err,
			)
			continue
		}

		k.getLogger(ctx).Info("normalized legacy swap limits to base-10",
			"vault", vault.Address,
			"min_swap_in_value", vault.MinSwapInValue,
			"max_swap_in_value", vault.MaxSwapInValue,
			"min_swap_out_value", vault.MinSwapOutValue,
			"max_swap_out_value", vault.MaxSwapOutValue,
		)
	}
}

// normalizeLegacySwapLimits rewrites the vault's swap-in and swap-out limit pairs with
// normalizeLegacySwapLimitPair and reports whether any limit changed.
func normalizeLegacySwapLimits(vault *types.VaultAccount) (bool, error) {
	pairs := []struct {
		name     string
		minLimit *string
		maxLimit *string
	}{
		{"swap in", &vault.MinSwapInValue, &vault.MaxSwapInValue},
		{"swap out", &vault.MinSwapOutValue, &vault.MaxSwapOutValue},
	}

	changed := false
	for _, pair := range pairs {
		pairChanged, err := normalizeLegacySwapLimitPair(pair.minLimit, pair.maxLimit)
		if err != nil {
			return false, fmt.Errorf("failed to normalize %s limits: %w", pair.name, err)
		}
		changed = changed || pairChanged
	}
	return changed, nil
}

// normalizeLegacySwapLimitPair rewrites one min and max pair with legacySwapLimitToDecimal,
// falling back to legacySwapLimitValue for both when the result fails ValidateSwapLimits, and
// reports whether either limit changed.
func normalizeLegacySwapLimitPair(minLimit, maxLimit *string) (bool, error) {
	normalizedMin, normalizedMax, err := convertSwapLimitPair(legacySwapLimitToDecimal, *minLimit, *maxLimit)
	if err != nil {
		return false, err
	}
	if types.ValidateSwapLimits(normalizedMin, normalizedMax) != nil {
		normalizedMin, normalizedMax, err = convertSwapLimitPair(legacySwapLimitValue, *minLimit, *maxLimit)
		if err != nil {
			return false, err
		}
	}

	changed := normalizedMin != *minLimit || normalizedMax != *maxLimit
	*minLimit, *maxLimit = normalizedMin, normalizedMax
	return changed, nil
}

// convertSwapLimitPair applies convert to a min and max swap limit.
func convertSwapLimitPair(convert func(string) (string, error), minLimit, maxLimit string) (string, string, error) {
	convertedMin, err := convert(minLimit)
	if err != nil {
		return "", "", fmt.Errorf("failed to convert min value: %w", err)
	}
	convertedMax, err := convert(maxLimit)
	if err != nil {
		return "", "", fmt.Errorf("failed to convert max value: %w", err)
	}
	return convertedMin, convertedMax, nil
}

// legacySwapLimitToDecimal returns limit unchanged when it is empty or a plain decimal literal,
// and otherwise its legacySwapLimitValue.
func legacySwapLimitToDecimal(limit string) (string, error) {
	if _, err := types.ParseIntString("swap limit", limit); limit == "" || err == nil {
		return limit, nil
	}
	return legacySwapLimitValue(limit)
}

// legacySwapLimitValue returns the canonical base-10 form of the value math.NewIntFromString
// reads from limit, leaving an empty limit empty.
func legacySwapLimitValue(limit string) (string, error) {
	if limit == "" {
		return "", nil
	}
	legacyValue, ok := math.NewIntFromString(limit)
	if !ok {
		return "", fmt.Errorf("limit is not an integer in any supported base")
	}
	return legacyValue.String(), nil
}

// migrateAccrualRemainderDefaults sets empty legacy InterestRemainder and FeeRemainder
// fields to an explicit zero. A vault it cannot persist is logged and skipped.
func (k Keeper) migrateAccrualRemainderDefaults(ctx sdk.Context) {
	zero := math.LegacyZeroDec().String()

	for _, acc := range k.AuthKeeper.GetAllAccounts(ctx) {
		vault, ok := acc.(*types.VaultAccount)
		if !ok {
			continue
		}

		changed := false
		if vault.InterestRemainder == "" {
			vault.InterestRemainder = zero
			changed = true
		}
		if vault.FeeRemainder == "" {
			vault.FeeRemainder = zero
			changed = true
		}
		if !changed {
			continue
		}

		if err := k.SetVaultAccount(ctx, vault); err != nil {
			k.getLogger(ctx).Error("skipping accrual remainder normalization for vault that fails current validation",
				"vault", vault.Address,
				"err", err,
			)
		}
	}
}

// migrateHaltPausedVaultAccrual zeroes the current interest rate and accrual periods of every
// paused vault and removes its reconciliation queue entries, the state the paused-accrual
// invariant requires. The desired rate is kept so unpausing resumes at it. Idempotent.
//
// A vault that fails validation is still written, unvalidated, so no paused vault is left
// carrying accrual state.
func (k Keeper) migrateHaltPausedVaultAccrual(ctx sdk.Context) error {
	vaults, _, err := k.resolveVaults(ctx, "halting paused vault accrual")
	if err != nil {
		return err
	}

	for i := range vaults {
		vault := &vaults[i]
		if !vault.Paused {
			continue
		}

		if err := k.haltVaultAccrual(ctx, vault); err != nil {
			k.getLogger(ctx).Error("failed to remove paused vault from reconciliation queues; clearing its accrual periods anyway",
				"vault", vault.Address,
				"err", err,
			)
			clearAccrualPeriods(vault)
		}
		vault.CurrentInterestRate = types.ZeroInterestRate

		if err := k.SetVaultAccount(ctx, vault); err != nil {
			k.getLogger(ctx).Error("paused vault fails current validation; persisting halted accrual without validation",
				"vault", vault.Address,
				"err", err,
			)
			k.AuthKeeper.SetAccount(ctx, vault)
		}
	}

	return nil
}

// migrateSeedMaxAumFeeBips sets the max_aum_fee_bips param, which reads as zero on a chain that
// predates it, to DefaultMaxAumFeeBips or to default_aum_fee_bips when that is higher, so the
// stored params stay valid. A chain with no stored params gets the defaults. Vault fee rates are
// left unchanged. Idempotent.
func (k Keeper) migrateSeedMaxAumFeeBips(ctx sdk.Context) error {
	params, err := k.Params.Get(ctx)
	switch {
	case errors.Is(err, collections.ErrNotFound):
		params = types.DefaultParams()
	case err != nil:
		return fmt.Errorf("failed to retrieve params: %w", err)
	case params.MaxAumFeeBips != 0:
		return nil
	default:
		params.MaxAumFeeBips = max(types.DefaultMaxAumFeeBips, params.DefaultAumFeeBips)
	}

	if err := k.Params.Set(ctx, params); err != nil {
		return fmt.Errorf("failed to persist max aum fee bips param: %w", err)
	}

	k.getLogger(ctx).Info("seeded max aum fee bips param", "max_aum_fee_bips", params.MaxAumFeeBips)

	return nil
}
