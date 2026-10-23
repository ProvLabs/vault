package types

import (
	"fmt"
	"math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// DefaultGenesisState returns the default genesis state
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params: DefaultParams(),
	}
}

// Validate performs basic genesis state validation returning an error upon any
// failure.
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}

	vaults := make(map[string]VaultAccount)
	for i := range gs.Vaults {
		if err := gs.Vaults[i].Validate(); err != nil {
			return fmt.Errorf("invalid vault at index %d: %w", i, err)
		}
		if _, exists := vaults[gs.Vaults[i].Address]; exists {
			return fmt.Errorf("duplicate vault address in genesis: %s", gs.Vaults[i].Address)
		}
		vaults[gs.Vaults[i].Address] = gs.Vaults[i]
	}

	payoutQueueAddrs := make(map[string]bool)
	for i, entry := range gs.PayoutTimeoutQueue {
		if _, err := sdk.AccAddressFromBech32(entry.Addr); err != nil {
			return fmt.Errorf("invalid payout timeout queue address at index %d: %w", i, err)
		}
		v, exists := vaults[entry.Addr]
		if !exists {
			return fmt.Errorf("payout timeout queue address at index %d is not an imported vault: %s", i, entry.Addr)
		}
		if payoutQueueAddrs[entry.Addr] {
			return fmt.Errorf("duplicate payout timeout queue entry for vault: %s", entry.Addr)
		}
		payoutQueueAddrs[entry.Addr] = true

		if entry.Time > math.MaxInt64 {
			return fmt.Errorf("payout timeout queue entry at index %d has time %d which exceeds max int64", i, entry.Time)
		}

		expectedPeriodTimeout := uint64(v.PeriodTimeout) //nolint:gosec // G115: the vault passed Validate, which rejects a negative PeriodTimeout.
		if entry.Time != expectedPeriodTimeout {
			return fmt.Errorf("payout timeout queue time mismatch for vault %s: expected %d, got %d", entry.Addr, expectedPeriodTimeout, entry.Time)
		}
	}

	verificationSetAddrs := make(map[string]bool)
	for i, addr := range gs.PayoutVerificationSet {
		if _, err := sdk.AccAddressFromBech32(addr); err != nil {
			return fmt.Errorf("invalid payout verification set address at index %d: %w", i, err)
		}
		v, exists := vaults[addr]
		if !exists {
			return fmt.Errorf("payout verification set address at index %d is not an imported vault: %s", i, addr)
		}
		if verificationSetAddrs[addr] {
			return fmt.Errorf("duplicate payout verification set entry for vault: %s", addr)
		}
		verificationSetAddrs[addr] = true

		if payoutQueueAddrs[addr] {
			return fmt.Errorf("vault %s is in both the payout verification set and the payout timeout queue", addr)
		}
		if v.PeriodTimeout != 0 {
			return fmt.Errorf("payout verification set vault %s has period timeout %d, expected 0", addr, v.PeriodTimeout)
		}
	}

	feeQueueAddrs := make(map[string]bool)
	for i, entry := range gs.FeeTimeoutQueue {
		if _, err := sdk.AccAddressFromBech32(entry.Addr); err != nil {
			return fmt.Errorf("invalid fee timeout queue address at index %d: %w", i, err)
		}
		v, exists := vaults[entry.Addr]
		if !exists {
			return fmt.Errorf("fee timeout queue address at index %d is not an imported vault: %s", i, entry.Addr)
		}
		if feeQueueAddrs[entry.Addr] {
			return fmt.Errorf("duplicate fee timeout queue entry for vault: %s", entry.Addr)
		}
		feeQueueAddrs[entry.Addr] = true

		if entry.Time > math.MaxInt64 {
			return fmt.Errorf("fee timeout queue entry at index %d has time %d which exceeds max int64", i, entry.Time)
		}

		expectedFeePeriodTimeout := uint64(v.FeePeriodTimeout) //nolint:gosec // G115: the vault passed Validate, which rejects a negative FeePeriodTimeout.
		if entry.Time != expectedFeePeriodTimeout {
			return fmt.Errorf("fee timeout queue time mismatch for vault %s: expected %d, got %d", entry.Addr, expectedFeePeriodTimeout, entry.Time)
		}
	}

	if err := gs.validatePendingSwapOutQueue(vaults); err != nil {
		return err
	}

	navKeys := make(map[string]bool)
	for i, entry := range gs.Navs {
		if _, err := sdk.AccAddressFromBech32(entry.VaultAddress); err != nil {
			return fmt.Errorf("invalid nav vault address at index %d: %w", i, err)
		}
		v, exists := vaults[entry.VaultAddress]
		if !exists {
			return fmt.Errorf("nav entry at index %d is not for an imported vault: %s", i, entry.VaultAddress)
		}
		if err := sdk.ValidateDenom(entry.Nav.Denom); err != nil {
			return fmt.Errorf("invalid nav denom at index %d: %w", i, err)
		}
		if entry.Nav.Denom == v.TotalShares.Denom {
			return fmt.Errorf("nav entry at index %d prices the vault share denom %s", i, entry.Nav.Denom)
		}
		if entry.Nav.Denom == entry.Nav.Price.Denom {
			return fmt.Errorf("nav entry at index %d has matching denom and price denom %q", i, entry.Nav.Denom)
		}
		if err := entry.Nav.Price.Validate(); err != nil {
			return fmt.Errorf("invalid nav price at index %d: %w", i, err)
		}
		if entry.Nav.Price.Denom != v.UnderlyingAsset {
			return fmt.Errorf("nav price denom at index %d %q is not the underlying asset for vault %s", i, entry.Nav.Price.Denom, entry.VaultAddress)
		}
		if entry.Nav.Volume.IsNil() || !entry.Nav.Volume.IsPositive() {
			return fmt.Errorf("nav volume at index %d must be positive", i)
		}
		if len(entry.Nav.Source) > MaxNAVSourceLength {
			return fmt.Errorf("nav source at index %d too long (expected <= %d, actual: %d)", i, MaxNAVSourceLength, len(entry.Nav.Source))
		}
		key := entry.VaultAddress + "/" + entry.Nav.Denom
		if navKeys[key] {
			return fmt.Errorf("duplicate nav entry for vault %s denom %s", entry.VaultAddress, entry.Nav.Denom)
		}
		navKeys[key] = true
	}

	return nil
}

// validatePendingSwapOutQueue checks each pending swap-out entry against its
// owning vault and enforces the two cross-entry invariants the queue's storage
// relies on: ids are unique because the queue keeps a unique index on them, and
// the latest sequence number exceeds every imported id because it is the next id
// the runtime hands out.
func (gs GenesisState) validatePendingSwapOutQueue(vaults map[string]VaultAccount) error {
	seenIDs := make(map[uint64]bool, len(gs.PendingSwapOutQueue.Entries))
	var highestID uint64
	for i, entry := range gs.PendingSwapOutQueue.Entries {
		if entry.SwapOut.VaultAddress == "" {
			return fmt.Errorf("nil SwapOut in pending swap out queue at index %d", i)
		}
		if _, err := sdk.AccAddressFromBech32(entry.SwapOut.VaultAddress); err != nil {
			return fmt.Errorf("invalid vault address in pending swap out queue at index %d: %w", i, err)
		}
		v, exists := vaults[entry.SwapOut.VaultAddress]
		if !exists {
			return fmt.Errorf("pending swap out queue vault address at index %d is not an imported vault: %s", i, entry.SwapOut.VaultAddress)
		}
		if err := entry.SwapOut.Validate(); err != nil {
			return fmt.Errorf("invalid pending swap out at index %d: %w", i, err)
		}
		if entry.Time < 0 {
			return fmt.Errorf("pending swap out queue entry at index %d has negative time %d", i, entry.Time)
		}
		if entry.SwapOut.RedeemDenom != v.UnderlyingAsset {
			return fmt.Errorf("pending swap out queue entry at index %d redeem denom %q is not the underlying asset %q of vault %s", i, entry.SwapOut.RedeemDenom, v.UnderlyingAsset, entry.SwapOut.VaultAddress)
		}
		if seenIDs[entry.Id] {
			return fmt.Errorf("duplicate pending swap out queue id %d at index %d", entry.Id, i)
		}
		seenIDs[entry.Id] = true
		if entry.Id > highestID {
			highestID = entry.Id
		}
	}

	if len(seenIDs) > 0 && gs.PendingSwapOutQueue.LatestSequenceNumber <= highestID {
		return fmt.Errorf("pending swap out queue latest sequence number %d must exceed the highest entry id %d", gs.PendingSwapOutQueue.LatestSequenceNumber, highestID)
	}
	return nil
}
