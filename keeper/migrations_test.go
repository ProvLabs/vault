package keeper_test

import (
	"fmt"

	"cosmossdk.io/collections"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	vault "github.com/provlabs/vault"
	"github.com/provlabs/vault/keeper"
	"github.com/provlabs/vault/types"
)

func (s *TestSuite) TestKeeper_MigrateAccrualRemainderDefaults() {
	zeroDec := sdkmath.LegacyZeroDec().String()
	carriedRemainder := "0.250000000000000000"

	runMigration := func() {
		s.Require().NoError(keeper.NewMigrator(s.simApp.VaultKeeper).Migrate3to4(s.ctx), "3->4 migration should succeed")
	}

	getVault := func(addr sdk.AccAddress) *types.VaultAccount {
		acct := s.simApp.AccountKeeper.GetAccount(s.ctx, addr)
		s.Require().NotNil(acct, "vault account should exist after migration")
		vault, ok := acct.(*types.VaultAccount)
		s.Require().True(ok, "account at %s should be a VaultAccount", addr)
		return vault
	}

	tests := []struct {
		name                      string
		interestRemainder         string
		feeRemainder              string
		expectedInterestRemainder string
		expectedFeeRemainder      string
	}{
		{
			name:                      "legacy empty remainders normalize to explicit zero",
			interestRemainder:         "",
			feeRemainder:              "",
			expectedInterestRemainder: zeroDec,
			expectedFeeRemainder:      zeroDec,
		},
		{
			name:                      "only the empty remainder is normalized, a carried value is preserved",
			interestRemainder:         carriedRemainder,
			feeRemainder:              "",
			expectedInterestRemainder: carriedRemainder,
			expectedFeeRemainder:      zeroDec,
		},
		{
			name:                      "vault already carrying both remainders is left unchanged",
			interestRemainder:         carriedRemainder,
			feeRemainder:              carriedRemainder,
			expectedInterestRemainder: carriedRemainder,
			expectedFeeRemainder:      carriedRemainder,
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			shareDenom := "vshareremainder"
			s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin("ylds", 1_000_000), s.adminAddr)
			_, err := s.k.CreateVault(s.ctx, &types.MsgCreateVaultRequest{
				Admin:           s.adminAddr.String(),
				ShareDenom:      shareDenom,
				UnderlyingAsset: "ylds",
			})
			s.Require().NoError(err, "failed to create vault for share denom %s", shareDenom)

			vaultAddr := types.GetVaultAddress(shareDenom)
			vault := getVault(vaultAddr)
			vault.InterestRemainder = tc.interestRemainder
			vault.FeeRemainder = tc.feeRemainder
			s.simApp.AccountKeeper.SetAccount(s.ctx, vault)

			nonVaultAddr := sdk.AccAddress([]byte("non-vault-account-addr____"))
			s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, nonVaultAddr))

			runMigration()

			got := getVault(vaultAddr)
			s.Equal(tc.expectedInterestRemainder, got.InterestRemainder,
				"interest remainder after migration mismatch for vault %s", vaultAddr)
			s.Equal(tc.expectedFeeRemainder, got.FeeRemainder,
				"fee remainder after migration mismatch for vault %s", vaultAddr)

			gotNonVault := s.simApp.AccountKeeper.GetAccount(s.ctx, nonVaultAddr)
			s.Require().NotNil(gotNonVault, "non-vault account should still exist after migration")
			_, isVault := gotNonVault.(*types.VaultAccount)
			s.False(isVault, "non-vault account must not be converted by the migration")

			runMigration()

			got = getVault(vaultAddr)
			s.Equal(tc.expectedInterestRemainder, got.InterestRemainder,
				"the 3->4 migration should be idempotent for the interest remainder of vault %s", vaultAddr)
			s.Equal(tc.expectedFeeRemainder, got.FeeRemainder,
				"the 3->4 migration should be idempotent for the fee remainder of vault %s", vaultAddr)
		})
	}
}

func (s *TestSuite) TestKeeper_MigrateLegacySwapLimits() {
	const (
		underlyingDenom  = "uylds.fcc"
		shareDenom       = "vsharelegacylimits"
		raisedMaxSwapOut = "5000000"
	)

	tests := []struct {
		name             string
		legacy           swapLimits
		expected         swapLimits
		expectedWriteErr string
	}{
		{
			name:     "hexadecimal limit converts to the value the legacy parser read",
			legacy:   swapLimits{minSwapIn: "0x10"},
			expected: swapLimits{minSwapIn: "16"},
		},
		{
			name:     "uppercase hexadecimal prefix converts to the value the legacy parser read",
			legacy:   swapLimits{maxSwapIn: "0X1F"},
			expected: swapLimits{maxSwapIn: "31"},
		},
		{
			name:     "binary limit converts to the value the legacy parser read",
			legacy:   swapLimits{minSwapOut: "0b101"},
			expected: swapLimits{minSwapOut: "5"},
		},
		{
			name:     "0o octal limit converts to the value the legacy parser read",
			legacy:   swapLimits{maxSwapOut: "0o17"},
			expected: swapLimits{maxSwapOut: "15"},
		},
		{
			name:     "underscore separated limit converts to its plain digits",
			legacy:   swapLimits{maxSwapIn: "1_000"},
			expected: swapLimits{maxSwapIn: "1000"},
		},
		{
			name:     "explicit plus sign is dropped",
			legacy:   swapLimits{minSwapIn: "+25"},
			expected: swapLimits{minSwapIn: "25"},
		},
		{
			name:     "leading-zero limit keeps its base-10 reading instead of the legacy octal value",
			legacy:   swapLimits{minSwapIn: "0100", maxSwapIn: "0200"},
			expected: swapLimits{minSwapIn: "0100", maxSwapIn: "0200"},
		},
		{
			name:     "empty limits stay empty",
			legacy:   swapLimits{},
			expected: swapLimits{},
		},
		{
			name:     "canonical base-10 limits are untouched",
			legacy:   swapLimits{minSwapIn: "10", maxSwapIn: "1000", minSwapOut: "20", maxSwapOut: "2000"},
			expected: swapLimits{minSwapIn: "10", maxSwapIn: "1000", minSwapOut: "20", maxSwapOut: "2000"},
		},
		{
			name:     "two legacy limits on one vault are both converted and a canonical neighbor is kept",
			legacy:   swapLimits{minSwapIn: "0x10", maxSwapIn: "0b1100100", minSwapOut: "7"},
			expected: swapLimits{minSwapIn: "16", maxSwapIn: "100", minSwapOut: "7"},
		},
		{
			name:     "all four limits in different legacy forms are converted",
			legacy:   swapLimits{minSwapIn: "0x1", maxSwapIn: "1_000_000", minSwapOut: "0b10", maxSwapOut: "0o777"},
			expected: swapLimits{minSwapIn: "1", maxSwapIn: "1000000", minSwapOut: "2", maxSwapOut: "511"},
		},
		{
			name:     "leading-zero minimum that base-10 would put above a hexadecimal maximum keeps its legacy octal value",
			legacy:   swapLimits{minSwapIn: "0100", maxSwapIn: "0x50"},
			expected: swapLimits{minSwapIn: "64", maxSwapIn: "80"},
		},
		{
			name:     "leading-zero minimum that base-10 would put above a decimal maximum keeps its legacy octal value",
			legacy:   swapLimits{minSwapOut: "0100", maxSwapOut: "70"},
			expected: swapLimits{minSwapOut: "64", maxSwapOut: "70"},
		},
		{
			name:     "inverted swap-in pair falls back to legacy values while the swap-out pair converts normally",
			legacy:   swapLimits{minSwapIn: "0100", maxSwapIn: "70", minSwapOut: "0100", maxSwapOut: "0x100"},
			expected: swapLimits{minSwapIn: "64", maxSwapIn: "70", minSwapOut: "0100", maxSwapOut: "256"},
		},
		{
			name:             "limit unreadable in any base leaves the vault unchanged, including its convertible limits",
			legacy:           swapLimits{minSwapIn: "not-a-number", maxSwapIn: "0x50"},
			expected:         swapLimits{minSwapIn: "not-a-number", maxSwapIn: "0x50"},
			expectedWriteErr: "invalid min value",
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			vaultAddr := s.setupBaseVault(underlyingDenom, shareDenom).GetAddress()
			s.writeSwapLimitsUnvalidated(vaultAddr, tc.legacy)
			migrator := keeper.NewMigrator(s.simApp.VaultKeeper)

			s.Require().NoError(migrator.Migrate3to4(s.ctx), "3->4 migration should succeed with legacy swap limits %+v", tc.legacy)

			migrated, err := s.k.GetVault(s.ctx, vaultAddr)
			s.Require().NoError(err, "should get vault %s after the migration", vaultAddr)
			s.Assert().Equal(tc.expected, swapLimitsOf(migrated), "swap limits of vault %s after the migration", vaultAddr)

			s.Require().NoError(migrator.Migrate3to4(s.ctx), "second 3->4 migration run should succeed")

			rerun, err := s.k.GetVault(s.ctx, vaultAddr)
			s.Require().NoError(err, "should get vault %s after the second migration run", vaultAddr)
			s.Assert().Equal(migrated, rerun, "second migration run should change nothing on vault %s", vaultAddr)

			err = s.k.SetMaxSwapOutValue(s.ctx, rerun, raisedMaxSwapOut, s.adminAddr.String())
			if tc.expectedWriteErr != "" {
				s.Require().ErrorContains(err, tc.expectedWriteErr, "vault %s skipped by the migration should still fail validation on write", vaultAddr)
				return
			}
			s.Require().NoError(err, "setting max swap out on migrated vault %s should succeed", vaultAddr)

			expectedAfterWrite := tc.expected
			expectedAfterWrite.maxSwapOut = raisedMaxSwapOut
			written, err := s.k.GetVault(s.ctx, vaultAddr)
			s.Require().NoError(err, "should get vault %s after the post-migration write", vaultAddr)
			s.Assert().Equal(expectedAfterWrite, swapLimitsOf(written), "swap limits of vault %s after the post-migration write", vaultAddr)
		})
	}
}

func (s *TestSuite) TestKeeper_MigrateHaltPausedVaultAccrual() {
	const (
		underlyingDenom = "uylds.fcc"
		shareDenom      = "vsharepausedaccrual"
		liveRate        = "0.05"
	)
	openPeriodStart := int64(1_700_000_000)
	openPeriodTimeout := openPeriodStart + keeper.AutoReconcileTimeout

	tests := []struct {
		name                string
		forced              bool
		accrual             accrualState
		failsValidation     bool
		expectedDesiredRate string
	}{
		{
			name:                "paused vault with a live rate and an open interest period in the verification set",
			accrual:             accrualState{currentRate: liveRate, periodStart: openPeriodStart},
			expectedDesiredRate: liveRate,
		},
		{
			name:                "paused vault with a live rate and pending payout and fee timeouts",
			accrual:             accrualState{currentRate: liveRate, periodStart: openPeriodStart, periodTimeout: openPeriodTimeout, feePeriodStart: openPeriodStart, feePeriodTimeout: openPeriodTimeout},
			expectedDesiredRate: liveRate,
		},
		{
			name:                "force-paused vault with open periods",
			forced:              true,
			accrual:             accrualState{periodStart: openPeriodStart, feePeriodStart: openPeriodStart, feePeriodTimeout: openPeriodTimeout},
			expectedDesiredRate: types.ZeroInterestRate,
		},
		{
			name:                "paused vault already holding no accrual state",
			accrual:             accrualState{},
			expectedDesiredRate: types.ZeroInterestRate,
		},
		{
			name:                "paused vault that fails validation is still halted",
			accrual:             accrualState{periodStart: openPeriodStart},
			failsValidation:     true,
			expectedDesiredRate: "not-a-rate",
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			vaultAddr := s.setupBaseVault(underlyingDenom, shareDenom).GetAddress()
			s.pauseVaultWithAccrualState(vaultAddr, tc.forced, tc.accrual)
			if tc.failsValidation {
				s.writeVaultDesiredRate(vaultAddr, tc.expectedDesiredRate)
			}

			for _, run := range []string{"first", "repeated"} {
				s.Require().NoError(keeper.NewMigrator(s.simApp.VaultKeeper).Migrate3to4(s.ctx), "%s 3->4 migration should succeed", run)

				migrated, err := s.k.GetVault(s.ctx, vaultAddr)
				s.Require().NoError(err, "should get vault %s after the %s migration", vaultAddr, run)
				s.Assert().True(migrated.Paused, "vault should stay paused after the %s migration", run)
				s.Assert().Equal(types.ZeroInterestRate, migrated.CurrentInterestRate, "current rate should be zero after the %s migration", run)
				s.Assert().Equal(tc.expectedDesiredRate, migrated.DesiredInterestRate, "desired rate should be kept by the %s migration", run)
				s.Assert().Zero(migrated.PeriodStart, "interest period start should be cleared by the %s migration", run)
				s.Assert().Zero(migrated.PeriodTimeout, "payout timeout should be cleared by the %s migration", run)
				s.Assert().Zero(migrated.FeePeriodStart, "fee period start should be cleared by the %s migration", run)
				s.Assert().Zero(migrated.FeePeriodTimeout, "fee timeout should be cleared by the %s migration", run)
				s.assertInReconciliationQueues(vaultAddr, false)

				msg, broken := keeper.PausedAccrualInvariant(s.k)(s.ctx)
				s.Assert().False(broken, "paused-accrual invariant should hold after the %s migration, message was: %s", run, msg)
			}
		})
	}
}

func (s *TestSuite) TestKeeper_MigrateHaltPausedVaultAccrual_LeavesLiveVaultAccruing() {
	const (
		underlyingDenom = "uylds.fcc"
		shareDenom      = "vsharelive"
		liveRate        = "0.05"
	)
	vaultAddr := s.setupBaseVault(underlyingDenom, shareDenom).GetAddress()
	_, err := keeper.NewMsgServer(s.simApp.VaultKeeper).UpdateInterestRate(s.ctx, &types.MsgUpdateInterestRateRequest{
		Authority: s.adminAddr.String(), VaultAddress: vaultAddr.String(), NewRate: liveRate,
	})
	s.Require().NoError(err, "enabling interest on the live vault should succeed")
	before, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should get live vault %s before the migration", vaultAddr)

	s.Require().NoError(keeper.NewMigrator(s.simApp.VaultKeeper).Migrate3to4(s.ctx), "3->4 migration should succeed")

	after, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should get live vault %s after the migration", vaultAddr)
	s.Assert().Equal(before, after, "migration should not change an unpaused vault")
	s.assertInPayoutVerificationQueue(vaultAddr, true)
	s.assertInFeeTimeoutQueue(vaultAddr, true)
}

func (s *TestSuite) TestVaultModule_RunMigrations() {
	underlying := "uylds.fcc"
	zeroDec := sdkmath.LegacyZeroDec().String()
	currentVersion := uint64(vault.ConsensusVersion)

	tests := []struct {
		name                      string
		fromVersion               uint64
		expectedErr               string
		expectedInterestRemainder string
	}{
		{
			name:                      "vault pinned to v3 runs the v3->v4 migration",
			fromVersion:               3,
			expectedInterestRemainder: zeroDec,
		},
		{
			name:                      "version map already at the current ConsensusVersion is a no-op",
			fromVersion:               currentVersion,
			expectedInterestRemainder: "",
		},
		{
			name:        "vault pinned to v2 has no handler and fails the upgrade",
			fromVersion: 2,
			expectedErr: "no migration found for module vault from version 2 to version 3",
		},
		{
			name:        "vault pinned to v1 has no handler and fails the upgrade",
			fromVersion: 1,
			expectedErr: "no migration found for module vault from version 1 to version 2",
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			legacy := s.createLegacyVaultAccount("vsharerunmigrations", underlying, "")

			fromVM := s.simApp.ModuleManager.GetVersionMap()
			fromVM[types.ModuleName] = tc.fromVersion

			newVM, err := s.simApp.ModuleManager.RunMigrations(s.ctx, s.simApp.Configurator(), fromVM)
			if tc.expectedErr != "" {
				s.Require().ErrorContains(err, tc.expectedErr, "RunMigrations from vault version %d must fail without a registered handler", tc.fromVersion)
				return
			}
			s.Require().NoError(err, "RunMigrations from vault version %d should succeed", tc.fromVersion)
			s.Require().Equal(currentVersion, newVM[types.ModuleName], "vault module version should end at the current ConsensusVersion")

			acct := s.simApp.AccountKeeper.GetAccount(s.ctx, legacy.GetAddress())
			got, ok := acct.(*types.VaultAccount)
			s.Require().True(ok, "account at %s should remain a VaultAccount", legacy.Address)
			s.Equal(tc.expectedInterestRemainder, got.InterestRemainder, "interest remainder of vault %s after RunMigrations from version %d", legacy.Address, tc.fromVersion)
		})
	}
}

func (s *TestSuite) TestKeeper_SeedTotalValues() {
	underlyingDenom := "uylds.fcc"
	shareDenom := "vshare"
	heldDenom := "usdc"

	seed := func() error {
		return s.simApp.VaultKeeper.HydrateTotalValues(s.ctx)
	}

	requireInvariant := func(expectBroken bool, when string) {
		msg, broken := keeper.TotalValueInvariant(s.k)(s.ctx)
		s.Require().Equal(expectBroken, broken, "total value invariant state %s the seeding run: %s", when, msg)
	}

	tests := []struct {
		name string
		// setup stages chain state and returns the total the run must store for each vault,
		// keyed by bech32 address, plus the vaults that must be left with no stored total.
		setup                 func() (map[string]int64, []sdk.AccAddress)
		runs                  int
		invariantBrokenBefore bool
		invariantBrokenAfter  bool
	}{
		{
			name: "a vault whose total value was never materialized is seeded from the vault lookup",
			setup: func() (map[string]int64, []sdk.AccAddress) {
				v := s.setupHeldAssetVault(underlyingDenom, shareDenom, heldDenom, 1, 2)
				s.Require().NoError(
					FundAccount(s.ctx, s.simApp, v.PrincipalMarkerAddress(), sdk.NewCoins(
						sdk.NewInt64Coin(underlyingDenom, 1_000),
						sdk.NewInt64Coin(heldDenom, 10),
					)),
					"funding the principal should succeed",
				)
				s.dropStoredTotalValue(v.GetAddress())
				return map[string]int64{v.GetAddress().String(): 1_005}, nil
			},
			invariantBrokenBefore: true,
		},
		{
			name: "every vault in the lookup is seeded, restoring the total value invariant",
			setup: func() (map[string]int64, []sdk.AccAddress) {
				first := s.setupHeldAssetVault(underlyingDenom, shareDenom, heldDenom, 1, 2)
				second := s.setupBaseVault("uusd", "vsharetwo")
				s.Require().NoError(
					FundAccount(s.ctx, s.simApp, first.PrincipalMarkerAddress(), sdk.NewCoins(sdk.NewInt64Coin(heldDenom, 10))),
					"funding the first principal should succeed",
				)
				s.dropStoredTotalValue(first.GetAddress())
				s.dropStoredTotalValue(second.GetAddress())
				return map[string]int64{
					first.GetAddress().String():  5,
					second.GetAddress().String(): 0,
				}, nil
			},
			invariantBrokenBefore: true,
		},
		{
			name: "rerunning the seeding recomputes the same total",
			setup: func() (map[string]int64, []sdk.AccAddress) {
				v := s.setupHeldAssetVault(underlyingDenom, shareDenom, heldDenom, 1, 2)
				s.Require().NoError(
					FundAccount(s.ctx, s.simApp, v.PrincipalMarkerAddress(), sdk.NewCoins(sdk.NewInt64Coin(heldDenom, 10))),
					"funding the principal should succeed",
				)
				return map[string]int64{v.GetAddress().String(): 5}, nil
			},
			runs: 2,
		},
		{
			name: "a lookup entry with no vault account is skipped without failing the upgrade or the invariant",
			setup: func() (map[string]int64, []sdk.AccAddress) {
				orphan := sdk.AccAddress("orphanVaultAddress__")
				s.Require().NoError(s.k.Vaults.Set(s.ctx, orphan, []byte{}),
					"seeding an orphaned vault lookup entry should succeed")
				return nil, []sdk.AccAddress{orphan}
			},
			invariantBrokenBefore: false,
			invariantBrokenAfter:  false,
		},
		{
			name: "a vault that cannot be valued is skipped while every healthy vault still gets seeded",
			setup: func() (map[string]int64, []sdk.AccAddress) {
				healthy := s.setupBaseVault("uusd", "vsharetwo")
				s.Require().NoError(
					FundAccount(s.ctx, s.simApp, healthy.PrincipalMarkerAddress(), sdk.NewCoins(sdk.NewInt64Coin("uusd", 2_500))),
					"funding the healthy principal should succeed",
				)

				unvaluable, _, unvaluableUnderlying, unvaluableHeld := s.setupOversizedNAVVault()
				s.seedOversizedNAV(unvaluable, unvaluableHeld, unvaluableUnderlying, maxValidNAVPrice(), sdkmath.OneInt())
				s.fundPrincipalForBrokenValuation(unvaluable, sdk.NewCoins(
					sdk.NewInt64Coin(unvaluableHeld, 1),
					sdk.NewInt64Coin(unvaluableUnderlying, 100),
				))
				s.dropStoredTotalValue(healthy.GetAddress())

				return map[string]int64{healthy.GetAddress().String(): 2_500}, []sdk.AccAddress{unvaluable.GetAddress()}
			},
			invariantBrokenBefore: true,
			invariantBrokenAfter:  false,
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			expectedTotals, expectedUnseeded := tc.setup()

			requireInvariant(tc.invariantBrokenBefore, "before")

			runs := tc.runs
			if runs == 0 {
				runs = 1
			}
			for run := 1; run <= runs; run++ {
				s.Require().NoError(seed(), "seeding run %d must succeed; one unusable vault must never abort the upgrade", run)
			}

			for addr, expected := range expectedTotals {
				vaultAddr := sdk.MustAccAddressFromBech32(addr)
				stored, err := s.k.TotalValues.Get(s.ctx, vaultAddr)
				s.Require().NoError(err, "seeding should have stored a total for vault %s", vaultAddr)
				s.Require().Equal(sdkmath.NewInt(expected).String(), stored.String(),
					"seeded total mismatch for vault %s", vaultAddr)
			}

			for _, vaultAddr := range expectedUnseeded {
				_, err := s.k.TotalValues.Get(s.ctx, vaultAddr)
				s.Require().ErrorIs(err, collections.ErrNotFound,
					"no total should be stored for vault %s, which cannot be loaded or valued", vaultAddr)
			}

			requireInvariant(tc.invariantBrokenAfter, "after")
		})
	}
}

func (s *TestSuite) TestKeeper_RebuildNAVCounts() {
	underlying := "navcountunder"

	tests := []struct {
		name     string
		share    string
		denoms   []string
		expCount uint64
	}{
		{
			name:     "vault pricing no denoms records nothing",
			share:    "navcountnone",
			denoms:   nil,
			expCount: 0,
		},
		{
			name:     "vault pricing one denom records one",
			share:    "navcountone",
			denoms:   []string{"navcountasseta"},
			expCount: 1,
		},
		{
			name:     "vault pricing several denoms records each of them",
			share:    "navcountmany",
			denoms:   []string{"navcountassetb", "navcountassetc", "navcountassetd"},
			expCount: 3,
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			vault := s.setupBaseVault(underlying, tc.share)

			for _, denom := range tc.denoms {
				s.requireSimpleMarker(denom)
				nav := types.NewVaultNAV(denom, sdk.NewInt64Coin(underlying, 1), sdkmath.NewInt(1), "rebuildtest")
				s.Require().NoError(s.k.NAVs.Set(s.ctx, collections.Join(vault.GetAddress(), denom), nav),
					"failed to seed a NAV entry for %s", denom)
			}
			s.Require().NoError(s.k.NAVCounts.Remove(s.ctx, vault.GetAddress()),
				"failed to clear the NAV entry count so the rebuild has to derive it")

			s.Require().NoError(s.k.TestAccessor_rebuildNAVCounts(s.T(), s.ctx), "rebuilding NAV entry counts should succeed")

			count, err := s.k.NAVEntryCount(s.ctx, vault.GetAddress())
			s.Require().NoError(err, "failed to read the derived NAV entry count for vault %s", vault.Address)
			s.Require().Equal(tc.expCount, count,
				"the rebuild should derive %d priced denoms for vault %s", tc.expCount, vault.Address)

			s.Require().NoError(s.k.TestAccessor_rebuildNAVCounts(s.T(), s.ctx), "rebuilding NAV entry counts should be idempotent across retries")
			count, err = s.k.NAVEntryCount(s.ctx, vault.GetAddress())
			s.Require().NoError(err, "failed to re-read the NAV entry count for vault %s", vault.Address)
			s.Require().Equal(tc.expCount, count,
				"a repeated rebuild must not change the NAV entry count for vault %s", vault.Address)
		})
	}
}

func (s *TestSuite) TestKeeper_NAVTableOverTheCapCanStillBePruned() {
	underlying := "grandunder"
	share := "grandshares"
	vault := s.setupBaseVault(underlying, share)

	existingDenom := "grandheld"
	s.requireSimpleMarker(existingDenom)
	existing := types.NewVaultNAV(existingDenom, sdk.NewInt64Coin(underlying, 1), sdkmath.NewInt(1), "grandtest")
	s.Require().NoError(s.k.NAVs.Set(s.ctx, collections.Join(vault.GetAddress(), existingDenom), existing),
		"failed to seed an existing NAV entry on the over-cap vault")

	overCap := uint64(types.MaxVaultNAVEntries + 1)
	s.Require().NoError(s.k.NAVCounts.Set(s.ctx, vault.GetAddress(), overCap),
		"failed to seed a recorded count above the cap")

	newDenom := "grandasset"
	s.requireSimpleMarker(newDenom)
	nav := types.NewVaultNAV(newDenom, sdk.NewInt64Coin(underlying, 1), sdkmath.NewInt(1), "grandtest")
	err := s.k.SetVaultNAV(s.ctx, vault, nav, s.adminAddr.String())
	s.Require().ErrorContains(err, fmt.Sprintf("max %d", types.MaxVaultNAVEntries),
		"a vault over the cap must not be able to price another denom")

	s.Require().NoError(s.k.RemoveVaultNAV(s.ctx, vault, existingDenom, s.adminAddr.String()),
		"an over-cap vault must still be able to prune entries")

	count, err := s.k.NAVEntryCount(s.ctx, vault.GetAddress())
	s.Require().NoError(err, "failed to read the NAV entry count for vault %s", vault.Address)
	s.Require().Equal(overCap-1, count,
		"pruning an entry must walk an over-cap vault back toward the cap")
}

func (s *TestSuite) TestKeeper_MigrateSeedMaxAumFeeBips() {
	shareDenom := "seedcap.shares"
	underlyingDenom := "seedcap.underlying"
	grandfatheredVaultBips := uint32(500)

	tests := []struct {
		name                string
		setup               func()
		expectedMaxBips     uint32
		expectedDefaultBips uint32
	}{
		{
			name:                "params stored without the cap, as an upgrading chain has them, are seeded at the default cap",
			setup:               func() { s.setAumFeeParams(types.DefaultAumFeeBips, 0) },
			expectedMaxBips:     types.DefaultMaxAumFeeBips,
			expectedDefaultBips: types.DefaultAumFeeBips,
		},
		{
			name:                "a default fee above the default cap seeds the cap at that default so params stay valid",
			setup:               func() { s.setAumFeeParams(250, 0) },
			expectedMaxBips:     250,
			expectedDefaultBips: 250,
		},
		{
			name:                "a cap already set by governance is left unchanged",
			setup:               func() { s.setAumFeeParams(10, 40) },
			expectedMaxBips:     40,
			expectedDefaultBips: 10,
		},
		{
			name: "no params stored at all are seeded with the defaults",
			setup: func() {
				s.Require().NoError(s.k.Params.Remove(s.ctx), "failed to clear stored params")
			},
			expectedMaxBips:     types.DefaultMaxAumFeeBips,
			expectedDefaultBips: types.DefaultAumFeeBips,
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			vaultAddr := s.CreateAndActivateVault(s.adminAddr, shareDenom, underlyingDenom)
			s.setVaultAumFeeBips(vaultAddr, grandfatheredVaultBips)
			tc.setup()

			migrator := keeper.NewMigrator(s.simApp.VaultKeeper)
			s.Require().NoError(migrator.Migrate3to4(s.ctx), "3->4 migration should succeed")
			s.assertAumFeeParamsAfterMigration(tc.expectedDefaultBips, tc.expectedMaxBips)

			s.Require().NoError(migrator.Migrate3to4(s.ctx), "the 3->4 migration should be idempotent across retries")
			s.assertAumFeeParamsAfterMigration(tc.expectedDefaultBips, tc.expectedMaxBips)

			vault, err := s.k.GetVault(s.ctx, vaultAddr)
			s.Require().NoError(err, "failed to get vault %s after the 3->4 migration", vaultAddr)
			s.Assert().Equal(grandfatheredVaultBips, vault.AumFeeBips, "the 3->4 migration must not change a vault's aum_fee_bips even when it is above the seeded cap")
		})
	}
}

// assertAumFeeParamsAfterMigration checks the stored AUM fee params are the expected values and still validate.
func (s *TestSuite) assertAumFeeParamsAfterMigration(expectedDefaultBips, expectedMaxBips uint32) {
	s.T().Helper()
	params, err := s.k.Params.Get(s.ctx)
	s.Require().NoError(err, "params should be readable after the 3->4 migration")
	s.Assert().Equal(expectedMaxBips, params.MaxAumFeeBips, "max_aum_fee_bips after the 3->4 migration")
	s.Assert().Equal(expectedDefaultBips, params.DefaultAumFeeBips, "default_aum_fee_bips must not change in the 3->4 migration")
	s.Assert().NoError(params.Validate(), "params after the 3->4 migration must pass validation")
}
