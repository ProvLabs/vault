package keeper

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Migrator wraps the Keeper to expose versioned migration handlers registered
// with the module Configurator via cfg.RegisterMigration. Each Migrate*to*
// method corresponds to a single ConsensusVersion bump and is invoked by the
// SDK module manager during RunMigrations when the stored module version is
// behind module.ConsensusVersion.
type Migrator struct {
	keeper *Keeper
}

// NewMigrator constructs a Migrator that delegates to the supplied Keeper.
func NewMigrator(k *Keeper) Migrator {
	return Migrator{keeper: k}
}

// Migrate3to4 advances the vault module from ConsensusVersion 3 to 4 by rewriting
// legacy non-decimal swap limits in base-10, normalizing the legacy empty accrual remainder
// fields on every VaultAccount to an explicit zero, halting accrual on every paused vault, and
// seeding the max_aum_fee_bips param.
func (m Migrator) Migrate3to4(ctx sdk.Context) error {
	m.keeper.migrateLegacySwapLimits(ctx)
	m.keeper.migrateAccrualRemainderDefaults(ctx)
	if err := m.keeper.migrateHaltPausedVaultAccrual(ctx); err != nil {
		return fmt.Errorf("failed to halt accrual on paused vaults: %w", err)
	}
	if err := m.keeper.migrateSeedMaxAumFeeBips(ctx); err != nil {
		return fmt.Errorf("failed to seed max aum fee bips param: %w", err)
	}
	return nil
}
