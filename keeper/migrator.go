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

// Migrate1to2 advances the vault module from ConsensusVersion 1 to 2 by
// flattening every vault to single-denom and enabling deposit protection on
// every vault's share marker. Both steps are idempotent across retries.
func (m Migrator) Migrate1to2(ctx sdk.Context) error {
	if err := m.keeper.migrateFlattenMixedDenomVaults(ctx); err != nil {
		return fmt.Errorf("failed to flatten mixed-denom vaults: %w", err)
	}
	if err := m.keeper.migrateEnableMarkerDepositProtection(ctx); err != nil {
		return fmt.Errorf("failed to enable marker deposit protection: %w", err)
	}
	return nil
}

// Migrate2to3 advances the vault module from ConsensusVersion 2 to 3 by enabling the
// gov_only_vault_creation param on mainnet, materializing every vault's total value, and deriving
// the NAV entry count MaxVaultNAVEntries is enforced against. The steps are independent and share
// a version because none of them has been released.
func (m Migrator) Migrate2to3(ctx sdk.Context) error {
	if err := m.keeper.migrateEnableGovOnlyVaultCreation(ctx); err != nil {
		return fmt.Errorf("failed to enable gov-only vault creation: %w", err)
	}
	if err := m.keeper.HydrateTotalValues(ctx); err != nil {
		return fmt.Errorf("failed to seed vault total values: %w", err)
	}
	if err := m.keeper.rebuildNAVCounts(ctx); err != nil {
		return fmt.Errorf("failed to seed vault nav entry counts: %w", err)
	}
	return nil
}

// Migrate3to4 advances the vault module from ConsensusVersion 3 to 4 by normalizing the
// legacy empty accrual remainder fields on every VaultAccount to an explicit zero and seeding
// the max_aum_fee_bips param.
func (m Migrator) Migrate3to4(ctx sdk.Context) error {
	m.keeper.migrateAccrualRemainderDefaults(ctx)
	if err := m.keeper.migrateSeedMaxAumFeeBips(ctx); err != nil {
		return fmt.Errorf("failed to seed max aum fee bips param: %w", err)
	}
	return nil
}
