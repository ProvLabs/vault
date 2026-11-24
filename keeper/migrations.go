package keeper

import (
	"errors"
	"fmt"

	"github.com/provlabs/vault/types"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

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
