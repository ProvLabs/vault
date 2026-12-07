package keeper_test

import (
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"testing"
	"time"

	"cosmossdk.io/collections"
	sdkmath "cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/crypto/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingexported "github.com/cosmos/cosmos-sdk/x/auth/vesting/exported"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/google/uuid"
	attrtypes "github.com/provenance-io/provenance/x/attribute/types"
	"github.com/provenance-io/provenance/x/exchange"
	markertypes "github.com/provenance-io/provenance/x/marker/types"
	metadatatypes "github.com/provenance-io/provenance/x/metadata/types"
	suite "github.com/stretchr/testify/suite"

	"github.com/provlabs/vault/interest"
	"github.com/provlabs/vault/keeper"
	"github.com/provlabs/vault/simapp"
	"github.com/provlabs/vault/simulation"
	"github.com/provlabs/vault/types"
	"github.com/provlabs/vault/utils"
)

// TestSuite wires up a full SimApp and exposes helpers for keeper tests.
type TestSuite struct {
	suite.Suite
	simApp *simapp.SimApp
	ctx    sdk.Context

	k keeper.Keeper

	adminAddr sdk.AccAddress
	// assetManagerAddr is the asset manager assigned by setupAssetSettlementVault; settlement
	// messages (AcceptAsset/RejectAsset) must be signed by it, never by the admin.
	assetManagerAddr sdk.AccAddress
	// govAuthority is the module's governance authority address, required to sign
	// governance-gated messages such as CreateVault and UpdateParams.
	govAuthority string
}

// SetupTest initializes a new SimApp and context for each test and seeds
// commonly used test fixtures such as the vault keeper and an admin address.
func (s *TestSuite) SetupTest() {
	s.simApp = simapp.Setup(s.T())
	s.ctx = s.simApp.NewContext(false).WithBlockTime(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	s.k = *s.simApp.VaultKeeper

	s.adminAddr = sdk.AccAddress("adminAddr___________")
	if !s.simApp.AccountKeeper.HasAccount(s.ctx, s.adminAddr) {
		s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, s.adminAddr))
	}

	s.assetManagerAddr = sdk.AccAddress("assetManagerAddr____")
	if !s.simApp.AccountKeeper.HasAccount(s.ctx, s.assetManagerAddr) {
		s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, s.assetManagerAddr))
	}

	s.govAuthority = s.k.GetAuthorityString()
}

// EnsureTechFeeAccount ensures that the AUM fee address account exists in the account keeper.
func (s *TestSuite) EnsureTechFeeAccount() sdk.AccAddress {
	provlabsAddr, err := s.k.GetAUMFeeAddress(s.ctx)
	s.Require().NoError(err, "failed to get AUM fee address")
	if !s.simApp.AccountKeeper.HasAccount(s.ctx, provlabsAddr) {
		s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, provlabsAddr))
	}
	return provlabsAddr
}

// Context returns the current sdk.Context associated with the suite.
func (s *TestSuite) Context() sdk.Context {
	return s.ctx
}

// SetContext replaces the current sdk.Context associated with the suite.
// Useful when a test needs to wrap the context with a new EventManager or
// modify block metadata mid-test.
func (s *TestSuite) SetContext(ctx sdk.Context) {
	s.ctx = ctx
}

// CreateAndFundAccount creates a fresh random account and funds it with the
// provided coin using the suite's bank keeper. It returns the new address.
func (s *TestSuite) CreateAndFundAccount(coin sdk.Coin) sdk.AccAddress {
	key2 := secp256k1.GenPrivKey()
	pub2 := key2.PubKey()
	addr2 := sdk.AccAddress(pub2.Address())
	FundAccount(s.ctx, s.simApp, addr2, sdk.Coins{coin})
	return addr2
}

// FundAccount mints the provided coins to the mint module account and then sends them to the
// given address, seeding balances in tests without faucet-style logic.
//
// It also calls SyncVaultValues, because the send bypasses marker send restrictions and so is
// invisible to the module's own accounting. Prefer a helper that does not sync when the test is
// about whether a production path reports its own change; syncing here would hide that.
func FundAccount(ctx context.Context, app *simapp.SimApp, addr sdk.AccAddress, amounts sdk.Coins) error {
	bankKeeper := app.BankKeeper
	if err := bankKeeper.MintCoins(ctx, minttypes.ModuleName, amounts); err != nil {
		return err
	}
	if err := bankKeeper.SendCoinsFromModuleToAccount(markertypes.WithBypass(ctx), minttypes.ModuleName, addr, amounts); err != nil {
		return err
	}
	return SyncVaultValues(sdk.UnwrapSDKContext(ctx), app)
}

// sendCoinsBypass moves coins with marker send restrictions bypassed, then re-derives vault totals.
// It is for arranging state, not for asserting that a production path reported its own change.
func (s *TestSuite) sendCoinsBypass(ctx context.Context, from, to sdk.AccAddress, amt sdk.Coins) error {
	if err := s.simApp.BankKeeper.SendCoins(ctx, from, to, amt); err != nil {
		return err
	}
	return SyncVaultValues(sdk.UnwrapSDKContext(ctx), s.simApp)
}

// withdrawMarkerCoins withdraws coins from a marker account and re-derives vault totals, for the
// same reason as sendCoinsBypass.
func (s *TestSuite) withdrawMarkerCoins(ctx sdk.Context, caller, recipient sdk.AccAddress, denom string, coins sdk.Coins) error {
	if err := s.simApp.MarkerKeeper.WithdrawCoins(ctx, caller, recipient, denom, coins); err != nil {
		return err
	}
	return SyncVaultValues(ctx, s.simApp)
}

// fundPrincipalForBrokenValuation funds a vault's principal out of band and drops its stored
// total, leaving a vault no consensus path can value. Use materializeTotalValue instead when
// valuation should succeed on a specific number.
func (s *TestSuite) fundPrincipalForBrokenValuation(vault *types.VaultAccount, coins sdk.Coins) {
	principal := vault.PrincipalMarkerAddress()
	s.Require().NoError(s.simApp.BankKeeper.MintCoins(s.ctx, minttypes.ModuleName, coins),
		"minting %s should succeed", coins)
	s.Require().NoError(
		s.simApp.BankKeeper.SendCoinsFromModuleToAccount(markertypes.WithBypass(s.ctx), minttypes.ModuleName, principal, coins),
		"funding the principal with %s should succeed", coins,
	)
	s.Require().NoError(
		s.k.TotalValues.Remove(s.ctx, vault.GetAddress()),
		"dropping the materialized total for vault %s should succeed", vault.GetAddress(),
	)
}

// dropStoredTotalValue removes a vault's materialized total, staging the "never materialized"
// state that seeding and the total-value invariant care about.
func (s *TestSuite) dropStoredTotalValue(vaultAddr sdk.AccAddress) {
	s.Require().NoError(s.k.TotalValues.Remove(s.ctx, vaultAddr),
		"dropping the stored total value for vault %s should succeed", vaultAddr)
}

// storedTotalValueExists reports whether a vault has a materialized total.
func (s *TestSuite) storedTotalValueExists(vaultAddr sdk.AccAddress) bool {
	found, err := s.k.TotalValues.Has(s.ctx, vaultAddr)
	s.Require().NoError(err, "checking for a materialized total on vault %s should succeed", vaultAddr)
	return found
}

// materializeTotalValue writes a vault's materialized total directly, staging a number the
// reporting paths could not have produced.
func (s *TestSuite) materializeTotalValue(vaultAddr sdk.AccAddress, total sdkmath.Int) {
	s.Require().NoError(s.k.TotalValues.Set(s.ctx, vaultAddr, total),
		"storing a materialized total of %s for vault %s should succeed", total, vaultAddr)
}

// SyncVaultValues re-derives every vault's materialized total value from current state. Tests
// that bypass marker send restrictions or write balances directly must call it so the stored
// total agrees with the balances again.
func SyncVaultValues(ctx sdk.Context, app *simapp.SimApp) error {
	k := app.VaultKeeper
	for _, acc := range app.AccountKeeper.GetAllAccounts(ctx) {
		vault, ok := acc.(*types.VaultAccount)
		if !ok {
			continue
		}
		if _, err := k.RecomputeTotalValue(ctx, *vault); err != nil {
			return fmt.Errorf("failed to sync total value for vault %s: %w", vault.GetAddress(), err)
		}
	}
	return nil
}

// countingBankKeeper wraps a types.BankKeeper and records how often the
// balance-lookup methods are called. It lets a test assert that a keeper path
// stays bounded to targeted GetBalance lookups over a known denom set and never
// falls back to the unbounded GetAllBalances walk. This is the regression guard
// for GetTVV, whose cost must scale with the denoms the vault
// actually values rather than everything parked at the principal marker.
//
// Only the two lookup methods are overridden; every other BankKeeper method is
// promoted from the embedded interface and delegates to the real keeper.
type countingBankKeeper struct {
	types.BankKeeper
	getAllBalancesCalls int
	getBalanceCalls     int
}

// GetAllBalances records the call before delegating to the wrapped keeper.
func (c *countingBankKeeper) GetAllBalances(ctx context.Context, addr sdk.AccAddress) sdk.Coins {
	c.getAllBalancesCalls++
	return c.BankKeeper.GetAllBalances(ctx, addr)
}

// GetBalance records the call before delegating to the wrapped keeper.
func (c *countingBankKeeper) GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin {
	c.getBalanceCalls++
	return c.BankKeeper.GetBalance(ctx, addr, denom)
}

// TestKeeperTestSuite is the entrypoint that runs the keeper TestSuite with testify.
func TestKeeperTestSuite(t *testing.T) {
	suite.Run(t, new(TestSuite))
}

// assertInPayoutVerificationQueue asserts whether a vault address is present in
// the payout verification set, matching the expectation flag.
func (s *TestSuite) assertInPayoutVerificationQueue(vaultAddr sdk.AccAddress, shouldContain bool) {
	isInQueue, err := s.k.PayoutVerificationSet.Has(s.ctx, vaultAddr)
	s.Require().NoError(err, "should not error checking queue")
	s.Assert().Equal(shouldContain, isInQueue, "vault should be enqueued in payout verification queue at expected period start")
}

// assertSinglePayoutTimeoutAt asserts the vault has exactly one PayoutTimeoutQueue entry and that it is
// keyed at the expected timeout.
func (s *TestSuite) assertSinglePayoutTimeoutAt(vaultAddr sdk.AccAddress, expected int64) {
	count := 0
	found := false
	err := s.k.PayoutTimeoutQueue.Walk(s.ctx, func(timeout uint64, addr sdk.AccAddress) (bool, error) {
		if addr.Equals(vaultAddr) {
			count++
			found = found || timeout == uint64(expected)
		}
		return false, nil
	})
	s.Require().NoError(err, "walking the payout timeout queue should not error")
	s.Assert().True(found, "missing payout timeout entry at %d for vault %s", expected, vaultAddr)
	s.Assert().Equal(1, count, "there should be exactly one payout timeout entry for vault %s", vaultAddr)
}

// countPayoutTimeoutsForVault returns how many PayoutTimeoutQueue entries exist for a vault,
// regardless of the timeout they are keyed under.
func (s *TestSuite) countPayoutTimeoutsForVault(vaultAddr sdk.AccAddress) int {
	count := 0
	err := s.k.PayoutTimeoutQueue.Walk(s.ctx, func(_ uint64, addr sdk.AccAddress) (bool, error) {
		if addr.Equals(vaultAddr) {
			count++
		}
		return false, nil
	})
	s.Require().NoError(err, "walking the payout timeout queue should not error")
	return count
}

// writeVaultDesiredRate writes a desired interest rate straight through the auth keeper, bypassing the
// validation SetVaultAccount performs, so tests can install a rate the module would reject and later
// repair it. It returns the stored vault.
func (s *TestSuite) writeVaultDesiredRate(vaultAddr sdk.AccAddress, rate string) *types.VaultAccount {
	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "GetVault should not error for vault %s", vaultAddr)
	s.Require().NotNil(vault, "vault %s should exist before its desired rate is rewritten", vaultAddr)
	vault.DesiredInterestRate = rate
	s.k.AuthKeeper.SetAccount(s.ctx, vault)
	return vault
}

// swapLimits holds the four per-swap value limits a VaultAccount stores.
type swapLimits struct {
	minSwapIn  string
	maxSwapIn  string
	minSwapOut string
	maxSwapOut string
}

// swapLimitsOf returns the four swap limits stored on the vault.
func swapLimitsOf(vault *types.VaultAccount) swapLimits {
	return swapLimits{
		minSwapIn:  vault.MinSwapInValue,
		maxSwapIn:  vault.MaxSwapInValue,
		minSwapOut: vault.MinSwapOutValue,
		maxSwapOut: vault.MaxSwapOutValue,
	}
}

// writeSwapLimitsUnvalidated writes swap limits straight through the auth keeper, bypassing the
// validation SetVaultAccount performs, so tests can install limits in a form only earlier
// releases accepted. It returns the stored vault.
func (s *TestSuite) writeSwapLimitsUnvalidated(vaultAddr sdk.AccAddress, limits swapLimits) *types.VaultAccount {
	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "GetVault should not error for vault %s", vaultAddr)
	s.Require().NotNil(vault, "vault %s should exist before its swap limits are rewritten", vaultAddr)
	vault.MinSwapInValue = limits.minSwapIn
	vault.MaxSwapInValue = limits.maxSwapIn
	vault.MinSwapOutValue = limits.minSwapOut
	vault.MaxSwapOutValue = limits.maxSwapOut
	s.k.AuthKeeper.SetAccount(s.ctx, vault)
	return vault
}

// requireUnpersistableVault installs an unparsable desired interest rate so the account still loads and
// prices normally while any later SetVaultAccount fails validation. It returns the stored vault.
func (s *TestSuite) requireUnpersistableVault(vaultAddr sdk.AccAddress) *types.VaultAccount {
	return s.writeVaultDesiredRate(vaultAddr, "not-a-rate")
}

// requireUnpriceableVault corrupts a held-denom NAV entry so GetTVV cannot value the vault, forcing the
// payout-ability forecast to error while the account itself stays valid.
func (s *TestSuite) requireUnpriceableVault(vaultAddr sdk.AccAddress) {
	s.Require().NoError(
		s.k.TestAccessor_corruptVaultNAV(s.T(), s.ctx, vaultAddr, "heldasset"),
		"corrupting the NAV entry should not error for vault %s", vaultAddr,
	)
}

// requireUnvaluableVault corrupts a held-denom NAV entry and drops the materialized total so any
// valuation must recompute and fail, letting tests drive the GetTVV/GetNetTVV error branches.
func (s *TestSuite) requireUnvaluableVault(vaultAddr sdk.AccAddress) {
	s.requireUnpriceableVault(vaultAddr)
	s.Require().NoError(
		s.k.TotalValues.Remove(s.ctx, vaultAddr),
		"removing the materialized total value should not error for vault %s", vaultAddr,
	)
}

// assertInPayoutTimeoutQueue asserts whether a vault address holds an entry in the payout
// timeout queue, under any timeout key, matching the expectation flag.
func (s *TestSuite) assertInPayoutTimeoutQueue(vaultAddr sdk.AccAddress, shouldContain bool) {
	payoutQueued := false
	err := s.k.PayoutTimeoutQueue.Walk(s.ctx, func(_ uint64, addr sdk.AccAddress) (bool, error) {
		payoutQueued = payoutQueued || addr.Equals(vaultAddr)
		return false, nil
	})
	s.Require().NoError(err, "walking the payout timeout queue should not error")
	s.Assert().Equal(shouldContain, payoutQueued, "payout timeout queue membership for vault %s", vaultAddr)
}

// assertInFeeTimeoutQueue asserts whether a vault address holds an entry in the fee timeout
// queue, under any timeout key, matching the expectation flag.
func (s *TestSuite) assertInFeeTimeoutQueue(vaultAddr sdk.AccAddress, shouldContain bool) {
	feeQueued := false
	err := s.k.FeeTimeoutQueue.Walk(s.ctx, func(_ uint64, addr sdk.AccAddress) (bool, error) {
		feeQueued = feeQueued || addr.Equals(vaultAddr)
		return false, nil
	})
	s.Require().NoError(err, "walking the fee timeout queue should not error")
	s.Assert().Equal(shouldContain, feeQueued, "fee timeout queue membership for vault %s", vaultAddr)
}

// assertInReconciliationQueues asserts whether a vault is present in the payout timeout queue,
// the fee timeout queue, and the payout verification set, matching the expectation flag.
func (s *TestSuite) assertInReconciliationQueues(vaultAddr sdk.AccAddress, shouldContain bool) {
	s.assertInPayoutTimeoutQueue(vaultAddr, shouldContain)
	s.assertInFeeTimeoutQueue(vaultAddr, shouldContain)
	s.assertInPayoutVerificationQueue(vaultAddr, shouldContain)
}

// createVaultWithDueInterestTimeout creates a funded vault with a due PayoutTimeoutQueue entry at
// dueTime, optionally paused, and returns the stored vault.
func (s *TestSuite) createVaultWithDueInterestTimeout(info VaultInfo, dueTime int64, paused bool) *types.VaultAccount {
	s.requireAddFinalizeAndActivateMarker(info.underlying, s.adminAddr)
	_, err := s.k.CreateVault(s.ctx, &types.MsgCreateVaultRequest{
		Admin:           s.adminAddr.String(),
		ShareDenom:      info.shareDenom,
		UnderlyingAsset: info.underlying.Denom,
	})
	s.Require().NoError(err, "CreateVault should not error for share denom %s", info.shareDenom)

	vault, err := s.k.GetVault(s.ctx, info.vaultAddr)
	s.Require().NoError(err, "GetVault should not error for vault %s", info.vaultAddr)
	vault.CurrentInterestRate = "0.1"
	vault.DesiredInterestRate = "0.1"
	vault.PeriodStart = dueTime
	vault.PeriodTimeout = dueTime
	vault.Paused = paused
	s.k.AuthKeeper.SetAccount(s.ctx, vault)

	s.Require().NoError(
		FundAccount(s.ctx, s.simApp, info.vaultAddr, sdk.NewCoins(sdk.NewInt64Coin(info.underlying.Denom, 1_000_000))),
		"funding reserves should not error for vault %s", info.vaultAddr,
	)
	s.Require().NoError(
		FundAccount(s.ctx, s.simApp, markertypes.MustGetMarkerAddress(info.shareDenom), sdk.NewCoins(info.underlying)),
		"funding principal should not error for marker %s", info.shareDenom,
	)
	s.Require().NoError(
		s.k.PayoutTimeoutQueue.Enqueue(s.ctx, dueTime, info.vaultAddr),
		"enqueuing due payout timeout should not error for vault %s", info.vaultAddr,
	)

	return vault
}

// createVaultWithDueFeeTimeout creates a funded vault with a due FeeTimeoutQueue entry at
// dueTime, optionally paused, for exercising the per-block visit budget.
func (s *TestSuite) createVaultWithDueFeeTimeout(shareDenom, underlyingDenom string, dueTime int64, paused bool) {
	vault := s.CreateVaultWithParams(shareDenom, underlyingDenom)
	vault.Paused = paused
	s.SetVaultRatesAndPeriod(vault, "0.0", "0.0", dueTime, dueTime)
	s.FundMarker(shareDenom, sdk.NewCoins(sdk.NewInt64Coin(underlyingDenom, 1_000_000_000)))
	s.Require().NoError(
		s.k.FeeTimeoutQueue.Enqueue(s.ctx, dueTime, vault.GetAddress()),
		"enqueuing due fee timeout should not error for vault %s", vault.GetAddress(),
	)
}

// countDuePayoutTimeouts returns the number of PayoutTimeoutQueue entries due at or before now.
func (s *TestSuite) countDuePayoutTimeouts(now int64) int {
	count := 0
	err := s.k.PayoutTimeoutQueue.WalkDue(s.ctx, now, func(_ uint64, _ sdk.AccAddress) (bool, error) {
		count++
		return false, nil
	})
	s.Require().NoError(err, "walking due payout timeouts should not error")
	return count
}

// countDueFeeTimeouts returns the number of FeeTimeoutQueue entries due at or before now.
func (s *TestSuite) countDueFeeTimeouts(now int64) int {
	count := 0
	err := s.k.FeeTimeoutQueue.WalkDue(s.ctx, now, func(_ uint64, _ sdk.AccAddress) (bool, error) {
		count++
		return false, nil
	})
	s.Require().NoError(err, "walking due fee timeouts should not error")
	return count
}

// countPayoutVerificationEntries returns the number of entries in the PayoutVerificationSet.
func (s *TestSuite) countPayoutVerificationEntries() int {
	count := 0
	err := s.k.PayoutVerificationSet.Walk(s.ctx, nil, func(_ sdk.AccAddress) (bool, error) {
		count++
		return false, nil
	})
	s.Require().NoError(err, "walking the payout verification set should not error")
	return count
}

// countVaultAccrualEntries returns how many accrual records a vault still holds across the
// payout timeout queue, the fee timeout queue, and the payout verification set. It is the
// observable signal that haltVaultAccrual removed a vault from the per-block work budgets.
func (s *TestSuite) countVaultAccrualEntries(vaultAddr sdk.AccAddress) int {
	count := 0
	err := s.k.PayoutTimeoutQueue.Walk(s.ctx, func(_ uint64, addr sdk.AccAddress) (bool, error) {
		if addr.Equals(vaultAddr) {
			count++
		}
		return false, nil
	})
	s.Require().NoError(err, "walking the payout timeout queue should not error")

	err = s.k.FeeTimeoutQueue.Walk(s.ctx, func(_ uint64, addr sdk.AccAddress) (bool, error) {
		if addr.Equals(vaultAddr) {
			count++
		}
		return false, nil
	})
	s.Require().NoError(err, "walking the fee timeout queue should not error")

	hasVerification, err := s.k.PayoutVerificationSet.Has(s.ctx, vaultAddr)
	s.Require().NoError(err, "reading the payout verification set should not error")
	if hasVerification {
		count++
	}

	return count
}

// countPendingSwapOuts returns the number of entries in the PendingSwapOutQueue.
func (s *TestSuite) countPendingSwapOuts() int {
	count := 0
	err := s.k.PendingSwapOutQueue.Walk(s.ctx, func(_ int64, _ uint64, _ sdk.AccAddress, _ types.PendingSwapOut) (bool, error) {
		count++
		return false, nil
	})
	s.Require().NoError(err, "walking the pending swap out queue should not error")
	return count
}

// assertBalance asserts the balance for the provided address and denom equals
// the expected amount.
func (s *TestSuite) assertBalance(addr sdk.AccAddress, denom string, expectedAmt sdkmath.Int) {
	balance := s.simApp.BankKeeper.GetBalance(s.ctx, addr, denom)
	s.Assert().Equal(expectedAmt.String(), balance.Amount.String(), "unexpected balance for %s", addr.String())
}

// assertVaultAndMarkerBalances asserts both the vault account and its marker
// account have the expected balances for the provided denom.
func (s *TestSuite) assertVaultAndMarkerBalances(vaultAddr sdk.AccAddress, shareDenom string, denom string, expectedVaultAmt, expectedMarkerAmt sdkmath.Int) {
	markerAddr := markertypes.MustGetMarkerAddress(shareDenom)

	s.assertBalance(vaultAddr, denom, expectedVaultAmt)
	s.assertBalance(markerAddr, denom, expectedMarkerAmt)
}

// normalizeEvents trims surrounding quotes from event attribute values to make
// event comparison in tests resilient to JSON/string formatting differences.
func normalizeEvents(events sdk.Events) sdk.Events {
	for i := range events {
		events[i] = normalizeEvent(events[i])
	}
	return events
}

// normalizeEvent trims surrounding quotes from event attribute values.
func normalizeEvent(event sdk.Event) sdk.Event {
	for i := range event.Attributes {
		event.Attributes[i].Value = strings.Trim(event.Attributes[i].Value, `"`)
	}
	return event
}

// attributeExpiry returns a fixed far-future expiration so suite attributes never expire under any block time.
func attributeExpiry() *time.Time {
	expiry := time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
	return &expiry
}

// SetupTechFeeAccount ensures the AUM fee collector account exists and has the required
// attributes to receive the specified restricted asset. It returns the fee collector address.
func (s *TestSuite) SetupTechFeeAccount(restrictedUnderlyingDenom string) sdk.AccAddress {
	provlabsAddr, err := s.k.GetAUMFeeAddress(s.ctx)
	s.Require().NoError(err, "failed to get AUM fee address")
	if !s.simApp.AccountKeeper.HasAccount(s.ctx, provlabsAddr) {
		s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, provlabsAddr))
	}

	if !s.simApp.NameKeeper.NameExists(s.ctx, restrictedUnderlyingDenom) {
		s.Require().NoError(s.simApp.NameKeeper.SetNameRecord(s.ctx, restrictedUnderlyingDenom, s.adminAddr, false), "should successfully bind name for %s", restrictedUnderlyingDenom)
	}
	attr := attrtypes.NewAttribute(restrictedUnderlyingDenom, provlabsAddr.String(), attrtypes.AttributeType_String, []byte("true"), attributeExpiry(), "")
	s.Require().NoError(s.simApp.AttributeKeeper.SetAttribute(s.ctx, attr, s.adminAddr), "should successfully set attribute for tech fee account")

	return provlabsAddr
}

// requireAddFinalizeAndActivateMarker creates a restricted marker with the
// provided denom and supply, then finalizes and activates it. It fails the
// test immediately on any error.
func (s *TestSuite) requireAddFinalizeAndActivateMarker(coin sdk.Coin, manager sdk.AccAddress, reqAttrs ...string) {
	if m, _ := s.simApp.MarkerKeeper.GetMarkerByDenom(s.ctx, coin.Denom); m != nil {
		return
	}
	markerAddr, err := markertypes.MarkerAddress(coin.Denom)
	markerType := markertypes.MarkerType_Coin
	if len(reqAttrs) > 0 {
		markerType = markertypes.MarkerType_RestrictedCoin
	}
	s.Require().NoError(err, "MarkerAddress(%q)", coin.Denom)

	// Ensure the tech fee and admin accounts exist
	if !s.simApp.AccountKeeper.HasAccount(s.ctx, s.adminAddr) {
		s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, s.adminAddr))
	}
	provlabsAddr, err := s.k.GetAUMFeeAddress(s.ctx)
	s.Require().NoError(err, "failed to get AUM fee address")
	if !s.simApp.AccountKeeper.HasAccount(s.ctx, provlabsAddr) {
		s.simApp.AccountKeeper.SetAccount(s.ctx, s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, provlabsAddr))
	}

	// Ensure the tech fee account has the required attributes for restricted markers
	for _, attrName := range reqAttrs {
		// Only set the name if it's not already bound
		if !s.simApp.NameKeeper.NameExists(s.ctx, attrName) {
			s.Require().NoError(s.simApp.NameKeeper.SetNameRecord(s.ctx, attrName, s.adminAddr, false), "should successfully bind the name")
		}
		attribute := attrtypes.NewAttribute(attrName, provlabsAddr.String(), attrtypes.AttributeType_String, []byte("true"), attributeExpiry(), "")
		s.Require().NoError(s.simApp.AttributeKeeper.SetAttribute(s.ctx, attribute, s.adminAddr), "should successfully set the required attribute on the tech fee account")
	}

	marker := &markertypes.MarkerAccount{
		BaseAccount: &authtypes.BaseAccount{Address: markerAddr.String()},
		Manager:     manager.String(),
		AccessControl: []markertypes.AccessGrant{
			{
				Address: manager.String(),
				Permissions: markertypes.AccessList{
					markertypes.Access_Mint, markertypes.Access_Burn,
					markertypes.Access_Deposit, markertypes.Access_Withdraw, markertypes.Access_Delete,
				},
			},
		},
		Status:                 markertypes.StatusProposed,
		Denom:                  coin.Denom,
		Supply:                 coin.Amount,
		MarkerType:             markerType,
		SupplyFixed:            true,
		AllowGovernanceControl: false,
		RequiredAttributes:     reqAttrs,
	}
	err = s.simApp.MarkerKeeper.AddFinalizeAndActivateMarker(s.ctx, marker)
	s.Require().NoError(err, "AddFinalizeAndActivateMarker(%s)", coin.Denom)
}

// requireAttribute grants attrName to addr, binding the attribute name first if needed.
func (s *TestSuite) requireAttribute(addr sdk.AccAddress, attrName string) {
	if !s.simApp.NameKeeper.NameExists(s.ctx, attrName) {
		s.Require().NoError(s.simApp.NameKeeper.SetNameRecord(s.ctx, attrName, s.adminAddr, false), "should successfully bind the attribute name %s", attrName)
	}
	attribute := attrtypes.NewAttribute(attrName, addr.String(), attrtypes.AttributeType_String, []byte("true"), attributeExpiry(), "")
	s.Require().NoError(s.simApp.AttributeKeeper.SetAttribute(s.ctx, attribute, s.adminAddr), "should successfully grant attribute %s to %s", attrName, addr)
}

// requireSendDeny freezes addr on the deny list of the denom's marker, the control an issuer
// uses to stop a sanctioned holder from sending a restricted asset.
func (s *TestSuite) requireSendDeny(denom string, addr sdk.AccAddress) {
	markerAddr := markertypes.MustGetMarkerAddress(denom)
	s.simApp.MarkerKeeper.AddSendDeny(s.ctx, markerAddr, addr)
	s.Require().True(s.simApp.MarkerKeeper.IsSendDeny(s.ctx, markerAddr, addr), "%s should be on the deny list of marker %s", addr, denom)
}

// requireSimpleMarker registers denom as an unrestricted Coin marker so it passes the
// marker-existence check in SetVaultNAV. Use this in tests that set NAVs for external
// asset denoms (e.g. "rwa", "bond") that are not otherwise created by setupBaseVault.
func (s *TestSuite) requireSimpleMarker(denom string) {
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(denom, 0), s.adminAddr)
}

// scopeSpecUUID is the scope specification every scope written by requireScope points at.
// The vault module never reads the specification, so a single shared value keeps the
// fixture minimal.
const scopeSpecUUID = "00000000-0000-4000-8000-0000000000ff"

// requireScope writes a metadata scope for the given scope UUID and returns the scope's
// value-owner denom (nft/<scope-id>), so it passes the scope-existence check in SetVaultNAV.
// Use this in tests that price a scope-backed asset, which cannot be registered as a marker.
func (s *TestSuite) requireScope(scopeUUID string) string {
	scopeID := metadatatypes.ScopeMetadataAddress(uuid.MustParse(scopeUUID))
	scope := metadatatypes.Scope{
		ScopeId:         scopeID,
		SpecificationId: metadatatypes.ScopeSpecMetadataAddress(uuid.MustParse(scopeSpecUUID)),
		Owners: []metadatatypes.Party{
			{Address: s.adminAddr.String(), Role: metadatatypes.PartyType_PARTY_TYPE_OWNER},
		},
	}
	s.Require().NoError(s.simApp.MetadataKeeper.SetScope(s.ctx, scope), "failed to write metadata scope %s", scopeID)
	return scopeID.Denom()
}

// requireRestrictedMarker creates, finalizes, and activates a restricted-coin marker for the
// denom with the suite admin holding full access. Callers seed holders via WithdrawCoins.
func (s *TestSuite) requireRestrictedMarker(denom string) {
	grants := []markertypes.AccessGrant{
		{Address: s.adminAddr.String(), Permissions: markertypes.AccessList{
			markertypes.Access_Mint, markertypes.Access_Burn, markertypes.Access_Withdraw,
			markertypes.Access_Admin, markertypes.Access_Transfer, markertypes.Access_Deposit,
		}},
	}
	marker := markertypes.NewMarkerAccount(
		authtypes.NewBaseAccountWithAddress(markertypes.MustGetMarkerAddress(denom)),
		sdk.NewInt64Coin(denom, 1_000_000),
		s.adminAddr,
		grants,
		markertypes.StatusProposed,
		markertypes.MarkerType_RestrictedCoin,
		false, true, false, []string{},
	)
	s.Require().NoError(s.simApp.MarkerKeeper.AddFinalizeAndActivateMarker(s.ctx, marker), "failed to create restricted marker %s", denom)
}

// setupAssetSettlementVault creates a single-denom vault (underlying asset only) and assigns
// the suite's assetManagerAddr as its asset manager, since settlement messages
// (AcceptAsset/RejectAsset) are asset-manager-only and must never be signed by the admin.
// The external asset a settlement trades against the underlying is a separate marker denom
// the caller registers and prices via the vault's internal NAV. It returns the vault and its
// principal marker address.
func (s *TestSuite) setupAssetSettlementVault(underlying, share string) (*types.VaultAccount, sdk.AccAddress) {
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(underlying, 1_000_000), s.adminAddr)

	vault, err := s.k.CreateVault(s.ctx, vaultAttrs{
		admin:      s.adminAddr.String(),
		share:      share,
		underlying: underlying,
	})
	s.Require().NoError(err, "failed to create settlement vault for share denom %s", share)

	_, err = keeper.NewMsgServer(s.simApp.VaultKeeper).SetAssetManager(s.ctx, &types.MsgSetAssetManagerRequest{
		Admin:        s.adminAddr.String(),
		VaultAddress: vault.GetAddress().String(),
		AssetManager: s.assetManagerAddr.String(),
	})
	s.Require().NoError(err, "failed to set asset manager %s on settlement vault %s", s.assetManagerAddr, vault.GetAddress())

	vault, err = s.k.GetVault(s.ctx, vault.GetAddress())
	s.Require().NoError(err, "failed to reload settlement vault %s after setting the asset manager", vault.GetAddress())

	return vault, vault.PrincipalMarkerAddress()
}

// createPayment creates an exchange payment from source to target and places the escrow hold.
// It returns the staged terms in the vault's Payment view, which is what an asset manager
// submits to approve settling it.
func (s *TestSuite) createPayment(source, target sdk.AccAddress, sourceAmount, targetAmount sdk.Coins, externalID string) types.Payment {
	payment := &exchange.Payment{
		Source:       source.String(),
		SourceAmount: sourceAmount,
		Target:       target.String(),
		TargetAmount: targetAmount,
		ExternalId:   externalID,
	}
	s.Require().NoError(s.simApp.ExchangeKeeper.CreatePayment(s.ctx, payment), "failed to create payment %q", externalID)
	return types.NewPaymentFromExchange(payment)
}

// cancelPayment cancels the source's pending payment and releases its escrow hold, which the
// source may do at any time and which frees the (source, external_id) label for reuse.
func (s *TestSuite) cancelPayment(source sdk.AccAddress, externalID string) {
	s.Require().NoError(
		s.simApp.ExchangeKeeper.CancelPayments(s.ctx, source, []string{externalID}),
		"failed to cancel payment %q", externalID,
	)
}

// acceptAssetScenario describes the shared fixture for an AcceptAsset settlement test:
// the vault denoms, an optional simple marker for the external asset, an optional seeded
// internal NAV, funding for the payment source and the vault principal, and the staged
// payment legs.
type acceptAssetScenario struct {
	underlying    string
	share         string
	assetMarker   string          // external asset denom to register as a simple marker; empty skips registration
	seedNav       *types.VaultNAV // internal NAV to seed before settlement; nil skips seeding
	fundSource    sdk.Coins       // coins minted to the payment source; zero skips funding
	fundPrincipal sdk.Coins       // coins minted to the vault principal; zero skips funding
	sourceAmount  sdk.Coins       // payment source leg
	targetAmount  sdk.Coins       // payment target leg
	externalID    string
	omitPayment   bool // skip staging the payment; the test stages its own or exercises a missing payment
}

// setupAcceptAssetScenario builds the common AcceptAsset test fixture: an asset-settlement
// vault, the optional asset marker and seeded NAV, a funded source account (which always
// carries a stake coin) and principal, and a staged payment from the source to the vault
// (unless omitPayment is set).
// It returns the vault, its principal marker address, the payment source address, and the
// staged payment's terms for the asset manager to approve (zero when omitPayment is set).
func (s *TestSuite) setupAcceptAssetScenario(sc acceptAssetScenario) (*types.VaultAccount, sdk.AccAddress, sdk.AccAddress, types.Payment) {
	vault, principalAddr := s.setupAssetSettlementVault(sc.underlying, sc.share)
	if sc.assetMarker != "" {
		s.requireSimpleMarker(sc.assetMarker)
	}

	if sc.seedNav != nil {
		s.Require().NoError(
			s.k.SetVaultNAV(s.ctx, vault, *sc.seedNav, s.adminAddr.String()),
			"failed to seed internal NAV for denom %s", sc.seedNav.Denom,
		)
	}

	source := s.CreateAndFundAccount(sdk.NewInt64Coin("stake", 1_000))
	if !sc.fundSource.IsZero() {
		s.Require().NoError(FundAccount(s.ctx, s.simApp, source, sc.fundSource), "failed to fund source with %s", sc.fundSource)
	}
	if !sc.fundPrincipal.IsZero() {
		s.Require().NoError(FundAccount(s.ctx, s.simApp, principalAddr, sc.fundPrincipal), "failed to fund principal with %s", sc.fundPrincipal)
	}

	var approved types.Payment
	if !sc.omitPayment {
		approved = s.createPayment(source, vault.GetAddress(), sc.sourceAmount, sc.targetAmount, sc.externalID)
	}
	return vault, principalAddr, source, approved
}

// requireTypedEventEmitted asserts that the given typed event was emitted on the current context.
func (s *TestSuite) requireTypedEventEmitted(want proto.Message) {
	s.T().Helper()
	expected, err := sdk.TypedEventToEvent(want)
	s.Require().NoError(err, "failed to convert expected typed event")

	found := false
	for _, ev := range s.ctx.EventManager().Events() {
		if ev.Type != expected.Type {
			continue
		}
		found = true
		s.Assert().Equal(normalizeEvent(expected), normalizeEvent(ev), "%s attributes mismatch", expected.Type)
	}
	s.Assert().Truef(found, "expected typed event %s to be emitted", expected.Type)
}

// requireAddFinalizeAndActivateReceiptMarker creates and activates a restricted marker
// for the given coin and grants the grantee full permissions (mint, burn, transfer,
// withdraw, deposit). This is used to replicate a receipt token. It fails the test if any step errors.
func (s *TestSuite) requireAddFinalizeAndActivateReceiptMarker(coin sdk.Coin, grantees ...sdk.AccAddress) {
	s.Require().NotEmpty(grantees, "requireAddFinalizeAndActivateReceiptMarker: grantees must not be empty")
	markerAddr, err := markertypes.MarkerAddress(coin.Denom)
	s.Require().NoError(err, "MarkerAddress(%q)", coin.Denom)

	// Ensure the tech fee account has any required attributes if this was a restricted marker.
	// For receipt markers, we usually don't have required attributes but we give the tech fee account transfer permission
	// so it can receive the tokens if the marker is restricted.
	provlabsAddr, err := s.k.GetAUMFeeAddress(s.ctx)
	s.Require().NoError(err, "failed to get AUM fee address")

	accessControl := make([]markertypes.AccessGrant, len(grantees)+1)
	for i, grantee := range grantees {
		accessControl[i] = markertypes.AccessGrant{
			Address: grantee.String(),
			Permissions: markertypes.AccessList{
				markertypes.Access_Mint,
				markertypes.Access_Burn,
				markertypes.Access_Transfer,
				markertypes.Access_Withdraw,
				markertypes.Access_Deposit,
			},
		}
	}
	accessControl[len(grantees)] = markertypes.AccessGrant{
		Address: provlabsAddr.String(),
		Permissions: markertypes.AccessList{
			markertypes.Access_Transfer,
			markertypes.Access_Deposit,
		},
	}

	marker := &markertypes.MarkerAccount{
		BaseAccount:            &authtypes.BaseAccount{Address: markerAddr.String()},
		Manager:                grantees[0].String(),
		AccessControl:          accessControl,
		Status:                 markertypes.StatusProposed,
		Denom:                  coin.Denom,
		Supply:                 coin.Amount,
		MarkerType:             markertypes.MarkerType_RestrictedCoin,
		SupplyFixed:            true,
		AllowGovernanceControl: false,
		RequiredAttributes:     nil,
	}

	err = s.simApp.MarkerKeeper.AddFinalizeAndActivateMarker(s.ctx, marker)
	s.Require().NoError(err, "AddFinalizeAndActivateMarker(%s)", coin.Denom)
}

// CoinToJSON returns a stable JSON string representation of an sdk.Coin suitable
// for inclusion in event attribute comparisons.
func CoinToJSON(coin sdk.Coin) string {
	return fmt.Sprintf("{\"denom\":\"%s\",\"amount\":\"%s\"}", coin.Denom, coin.Amount.String())
}

// createReceiveCoinsEvents constructs the standard bank events emitted when a
// module/account receives and mints the specified amount.
func createReceiveCoinsEvents(fromAddress, amount string) sdk.Events {
	events := sdk.NewEventManager().Events()
	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeCoinReceived,
		sdk.NewAttribute(banktypes.AttributeKeyReceiver, fromAddress),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))
	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeCoinMint,
		sdk.NewAttribute(banktypes.AttributeKeyMinter, fromAddress),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))
	return events
}

// createSendCoinEvents constructs the standard bank events emitted for a transfer
// of the given amount from one address to another.
func createSendCoinEvents(fromAddress, toAddress string, amount string) []sdk.Event {
	events := sdk.NewEventManager().Events()
	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeCoinSpent,
		sdk.NewAttribute(banktypes.AttributeKeySpender, fromAddress),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))
	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeCoinReceived,
		sdk.NewAttribute(banktypes.AttributeKeyReceiver, toAddress),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))
	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeTransfer,
		sdk.NewAttribute(banktypes.AttributeKeyRecipient, toAddress),
		sdk.NewAttribute(banktypes.AttributeKeySender, fromAddress),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))
	events = events.AppendEvent(sdk.NewEvent(
		"message",
		sdk.NewAttribute(banktypes.AttributeKeySender, fromAddress),
	))

	return events
}

// vaultAttrs is a simple implementation of the types.VaultCreator interface
// for use in testing.
type vaultAttrs struct {
	admin                  string
	share                  string
	underlying             string
	withdrawalDelaySeconds uint64
	minSwapIn              string
	minSwapOut             string
	maxSwapIn              string
	maxSwapOut             string
	authority              string
	expected               types.VaultAccount
}

func (v vaultAttrs) GetAdmin() string                  { return v.admin }
func (v vaultAttrs) GetShareDenom() string             { return v.share }
func (v vaultAttrs) GetUnderlyingAsset() string        { return v.underlying }
func (v vaultAttrs) GetWithdrawalDelaySeconds() uint64 { return v.withdrawalDelaySeconds }
func (v vaultAttrs) GetMinSwapInValue() string         { return v.minSwapIn }
func (v vaultAttrs) GetMinSwapOutValue() string        { return v.minSwapOut }
func (v vaultAttrs) GetMaxSwapInValue() string         { return v.maxSwapIn }
func (v vaultAttrs) GetMaxSwapOutValue() string        { return v.maxSwapOut }
func (v vaultAttrs) GetAuthority() string              { return v.authority }

// createSingleDenomVault creates a single-denom vault via keeper.CreateVault. It is the
// shared workhorse behind the base-vault helpers now that vaults are single-denom.
func (s *TestSuite) createSingleDenomVault(cfg vaultAttrs) *types.VaultAccount {
	vault, err := s.k.CreateVault(s.ctx, cfg)
	s.Require().NoError(err, "vault creation should succeed for share denom %s", cfg.share)
	return vault
}

// setupBaseVaultRestricted creates a single-denom vault with a restricted underlying asset.
// It establishes a marker for the underlying asset, requiring a specific attribute for
// transfers, and returns the newly created vault account.
func (s *TestSuite) setupBaseVaultRestricted(underlyingDenom, shareDenom string) *types.VaultAccount {
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(underlyingDenom, 2_000_000), s.adminAddr, simulation.RequiredMarkerAttribute)

	return s.createSingleDenomVault(vaultAttrs{
		admin:      s.adminAddr.String(),
		share:      shareDenom,
		underlying: underlyingDenom,
	})
}

// setupRestrictedVaultWithDeposit creates a vault over a restricted underlying asset and swaps the
// given amount in from a freshly attributed holder, leaving the deposit in the principal marker.
// It returns the vault and the depositor.
func (s *TestSuite) setupRestrictedVaultWithDeposit(underlyingDenom, shareDenom string, amount sdkmath.Int) (*types.VaultAccount, sdk.AccAddress) {
	vault := s.setupBaseVaultRestricted(underlyingDenom, shareDenom)
	depositor := s.fundRestrictedHolder(underlyingDenom, amount)

	_, err := s.k.SwapIn(s.ctx, vault.GetAddress(), depositor, sdk.NewCoin(underlyingDenom, amount))
	s.Require().NoError(err, "swapping %s%s into vault %s should succeed", amount, underlyingDenom, shareDenom)

	return vault, depositor
}

// fundRestrictedHolder creates an account holding the restricted marker's required attribute and
// withdraws the given amount of the restricted underlying asset to it.
func (s *TestSuite) fundRestrictedHolder(underlyingDenom string, amount sdkmath.Int) sdk.AccAddress {
	holder := s.CreateAndFundAccount(sdk.NewInt64Coin("stake", 1))
	s.grantRequiredMarkerAttribute(holder)
	s.Require().NoError(
		s.k.MarkerKeeper.WithdrawCoins(s.ctx, s.adminAddr, holder, underlyingDenom, sdk.NewCoins(sdk.NewCoin(underlyingDenom, amount))),
		"withdrawing %s%s to holder %s should succeed", amount, underlyingDenom, holder,
	)
	return holder
}

// grantRequiredMarkerAttribute assigns the attribute required by the restricted markers the test
// fixtures create, so the address may send and receive that restricted asset.
func (s *TestSuite) grantRequiredMarkerAttribute(addr sdk.AccAddress) {
	expiration := s.ctx.BlockTime().Add(365 * 24 * time.Hour)
	attribute := attrtypes.NewAttribute(simulation.RequiredMarkerAttribute, addr.String(), attrtypes.AttributeType_String, []byte("true"), &expiration, "")
	s.Require().NoError(
		s.simApp.AttributeKeeper.SetAttribute(s.ctx, attribute, s.adminAddr),
		"setting required attribute %s on %s should succeed", simulation.RequiredMarkerAttribute, addr,
	)
}

// revokeTechFeeAttribute deletes the AUM fee collector's required attribute for the restricted
// markers the test fixtures create, simulating an expiry, a revocation, or a governance change of
// the collection address to an unattributed one. It returns the fee collector address.
func (s *TestSuite) revokeTechFeeAttribute() sdk.AccAddress {
	feeCollector, err := s.k.GetAUMFeeAddress(s.ctx)
	s.Require().NoError(err, "failed to get AUM fee address")
	s.Require().NoError(
		s.simApp.AttributeKeeper.DeleteAttribute(s.ctx, feeCollector.String(), simulation.RequiredMarkerAttribute, nil, s.adminAddr),
		"revoking required attribute %s from fee collector %s should succeed", simulation.RequiredMarkerAttribute, feeCollector,
	)
	return feeCollector
}

// setupBaseVault creates and activates the marker for the underlying denom, withdraws some
// underlying coins to the admin, and creates a single-denom vault. It returns the newly
// created vault account.
func (s *TestSuite) setupBaseVault(underlyingDenom, shareDenom string) *types.VaultAccount {
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(underlyingDenom, 2_000_000), s.adminAddr)
	s.withdrawMarkerCoins(s.ctx, s.adminAddr, s.adminAddr, underlyingDenom, sdk.NewCoins(sdk.NewInt64Coin(underlyingDenom, 100_000)))

	return s.createSingleDenomVault(vaultAttrs{
		admin:      s.adminAddr.String(),
		share:      shareDenom,
		underlying: underlyingDenom,
	})
}

// CreateVaultWithParams creates a single-denom vault with the given share and underlying
// denoms and returns the vault account. The underlying marker must already exist.
func (s *TestSuite) CreateVaultWithParams(shareDenom, underlyingDenom string) *types.VaultAccount {
	return s.createSingleDenomVault(vaultAttrs{
		admin:      s.adminAddr.String(),
		share:      shareDenom,
		underlying: underlyingDenom,
	})
}

// CreateAndActivateVault creates a marker for the underlying asset and then creates the vault itself.
// It returns the newly created vault address.
func (s *TestSuite) CreateAndActivateVault(admin sdk.AccAddress, share, underlying string) sdk.AccAddress {
	s.requireAddFinalizeAndActivateMarker(sdk.NewCoin(underlying, sdkmath.NewInt(1000)), admin)
	_, err := s.k.CreateVault(s.ctx, &types.MsgCreateVaultRequest{
		Admin:           admin.String(),
		ShareDenom:      share,
		UnderlyingAsset: underlying,
	})
	s.Require().NoError(err, "failed to create vault for share denom %s and underlying %s", share, underlying)
	return types.GetVaultAddress(share)
}

// SetGovOnlyVaultCreation flips the module's gov_only_vault_creation param.
func (s *TestSuite) SetGovOnlyVaultCreation(govOnly bool) {
	params, err := s.k.Params.Get(s.ctx)
	s.Require().NoError(err, "failed to read params before setting gov_only_vault_creation to %t", govOnly)
	params.GovOnlyVaultCreation = govOnly
	s.Require().NoError(s.k.Params.Set(s.ctx, params), "failed to set gov_only_vault_creation to %t", govOnly)
}

// setMarkerMaxSupply overwrites the x/marker max_supply param.
func (s *TestSuite) setMarkerMaxSupply(maxSupply sdkmath.Int) {
	params := s.simApp.MarkerKeeper.GetParams(s.ctx)
	params.MaxSupply = maxSupply
	s.simApp.MarkerKeeper.SetParams(s.ctx, params)
}

// setupVaultWithBridgedOutShares creates a vault, deposits localAssets from the admin, then bridges
// bridgedOutShares of the minted shares to a remote chain using the admin as the bridge address.
func (s *TestSuite) setupVaultWithBridgedOutShares(underlyingDenom, shareDenom string, localAssets int64, bridgedOutShares sdk.Coin) *types.VaultAccount {
	vault := s.setupBaseVault(underlyingDenom, shareDenom)
	deposit := sdk.NewInt64Coin(underlyingDenom, localAssets)
	_, err := s.k.SwapIn(s.ctx, vault.GetAddress(), s.adminAddr, deposit)
	s.Require().NoError(err, "setup: swapping %s into vault %s should succeed", deposit, shareDenom)

	vault, err = s.k.GetVault(s.ctx, vault.GetAddress())
	s.Require().NoError(err, "setup: failed to reload vault %s after deposit", shareDenom)
	vault.BridgeEnabled = true
	vault.BridgeAddress = s.adminAddr.String()
	s.Require().NoError(s.k.SetVaultAccount(s.ctx, vault), "setup: failed to enable bridge for vault %s", shareDenom)

	_, err = keeper.NewMsgServer(s.simApp.VaultKeeper).BridgeBurnShares(s.ctx, &types.MsgBridgeBurnSharesRequest{
		VaultAddress: vault.GetAddress().String(),
		Bridge:       s.adminAddr.String(),
		Shares:       bridgedOutShares,
	})
	s.Require().NoError(err, "setup: bridging %s out of vault %s should succeed", bridgedOutShares, shareDenom)
	return vault
}

// setAumFeeParams overwrites the module's default_aum_fee_bips and max_aum_fee_bips params without validation.
func (s *TestSuite) setAumFeeParams(defaultAumFeeBips, maxAumFeeBips uint32) {
	params, err := s.k.Params.Get(s.ctx)
	s.Require().NoError(err, "failed to read params before setting default %d and max %d aum fee bips", defaultAumFeeBips, maxAumFeeBips)
	params.DefaultAumFeeBips = defaultAumFeeBips
	params.MaxAumFeeBips = maxAumFeeBips
	s.Require().NoError(s.k.Params.Set(s.ctx, params), "failed to set default %d and max %d aum fee bips", defaultAumFeeBips, maxAumFeeBips)
}

// setVaultAumFeeBips writes a vault's aum_fee_bips directly, bypassing the max_aum_fee_bips check.
func (s *TestSuite) setVaultAumFeeBips(vaultAddr sdk.AccAddress, bips uint32) {
	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "failed to get vault %s before setting aum fee bips to %d", vaultAddr, bips)
	vault.AumFeeBips = bips
	s.k.AuthKeeper.SetAccount(s.ctx, vault)
}

// FundMarker mints and sends the provided coins to the marker account associated with the share denom.
func (s *TestSuite) FundMarker(shareDenom string, coins sdk.Coins) {
	markerAddr := markertypes.MustGetMarkerAddress(shareDenom)
	s.Require().NoError(FundAccount(s.ctx, s.simApp, markerAddr, coins), "funding marker %s should not error", shareDenom)
}

// SetVaultRatesAndPeriod updates a vault's interest rates and fee period settings.
func (s *TestSuite) SetVaultRatesAndPeriod(vault *types.VaultAccount, currentRate, desiredRate string, feeStart, feeTimeout int64) {
	vault.CurrentInterestRate = currentRate
	vault.DesiredInterestRate = desiredRate
	vault.FeePeriodStart = feeStart
	vault.FeePeriodTimeout = feeTimeout
	s.k.AuthKeeper.SetAccount(s.ctx, vault)
}

// SetCtxBlockTime updates the suite's context block time and resets the event manager.
func (s *TestSuite) SetCtxBlockTime(t time.Time) {
	s.ctx = s.ctx.WithBlockTime(t).WithEventManager(sdk.NewEventManager())
}

// enqueueDueSwapOut creates a funded owner and base vault, swaps assets in, escrows the
// resulting shares into the vault account, and enqueues a due pending swap-out redeeming
// the underlying asset. It returns the owner, the escrowed shares, the request id, and the
// queued request. It consolidates the swap-out setup repeated across the payout tests.
func (s *TestSuite) enqueueDueSwapOut(underlyingDenom, shareDenom string, assets sdk.Coin, duePayoutTime int64) (sdk.AccAddress, sdk.Coin, uint64, types.PendingSwapOut) {
	ownerAddr := s.CreateAndFundAccount(assets)
	vault := s.setupBaseVault(underlyingDenom, shareDenom)

	minted, err := s.k.SwapIn(s.ctx, vault.GetAddress(), ownerAddr, assets)
	s.Require().NoError(err, "should successfully swap in assets for share denom %s", shareDenom)
	s.Require().NoError(
		s.k.BankKeeper.SendCoins(s.ctx, ownerAddr, vault.GetAddress(), sdk.NewCoins(*minted)),
		"should escrow %s shares into vault account %s", minted, vault.GetAddress(),
	)

	req := types.PendingSwapOut{
		Owner:        ownerAddr.String(),
		VaultAddress: vault.GetAddress().String(),
		RedeemDenom:  underlyingDenom,
		Shares:       *minted,
	}
	id, err := s.k.PendingSwapOutQueue.Enqueue(s.ctx, duePayoutTime, &req)
	s.Require().NoError(err, "should successfully enqueue due swap-out for share denom %s", shareDenom)

	return ownerAddr, *minted, id, req
}

// forceEnqueuePendingSwapOut writes a pending swap-out straight into the queue's indexed map,
// bypassing the validation performed by Enqueue and Import. Use it to reproduce malformed state
// that a hand-authored genesis or a state import could have committed to the store.
func (s *TestSuite) forceEnqueuePendingSwapOut(timestamp int64, id uint64, req types.PendingSwapOut) {
	vaultAddr, err := sdk.AccAddressFromBech32(req.VaultAddress)
	s.Require().NoError(err, "vault address %s should be valid", req.VaultAddress)
	s.Require().NoError(
		s.k.PendingSwapOutQueue.IndexedMap.Set(s.ctx, collections.Join3(timestamp, id, vaultAddr), req),
		"should force-write pending swap out %d into the queue at time %d", id, timestamp,
	)
}

// enqueueUnrefundableSwapOut enqueues an escrowed swap-out for a paused vault and then drains the
// escrowed shares, so every refund attempt fails deterministically the way a deactivated share
// marker or a revoked owner attribute would in production.
func (s *TestSuite) enqueueUnrefundableSwapOut(underlyingDenom, shareDenom string, assets sdk.Coin, duePayoutTime int64) (sdk.AccAddress, sdk.Coin, uint64) {
	ownerAddr, minted, reqID, _ := s.enqueueDueSwapOut(underlyingDenom, shareDenom, assets, duePayoutTime)
	vaultAddr := types.GetVaultAddress(shareDenom)

	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should get vault for share denom %s", shareDenom)
	vault.Paused = true
	s.Require().NoError(s.k.SetVaultAccount(s.ctx, vault), "should pause vault for share denom %s", shareDenom)

	s.Require().NoError(
		s.sendCoinsBypass(markertypes.WithBypass(s.ctx), vaultAddr, s.adminAddr, sdk.NewCoins(minted)),
		"should drain escrowed shares for share denom %s to force the refund to fail", shareDenom,
	)

	return ownerAddr, minted, reqID
}

// enqueueUnrefundableSwapOutCluster enqueues count identical unrefundable swap-outs against a single
// paused vault, reproducing a cluster of entries that all fail in the same block. It returns their ids.
func (s *TestSuite) enqueueUnrefundableSwapOutCluster(underlyingDenom, shareDenom string, assets sdk.Coin, duePayoutTime int64, count int) []uint64 {
	ownerAddr, minted, firstID := s.enqueueUnrefundableSwapOut(underlyingDenom, shareDenom, assets, duePayoutTime)

	req := types.PendingSwapOut{
		Owner:        ownerAddr.String(),
		VaultAddress: types.GetVaultAddress(shareDenom).String(),
		RedeemDenom:  underlyingDenom,
		Shares:       minted,
	}

	ids := []uint64{firstID}
	for i := 1; i < count; i++ {
		id, err := s.k.PendingSwapOutQueue.Enqueue(s.ctx, duePayoutTime, &req)
		s.Require().NoError(err, "should enqueue clustered swap-out %d of %d for share denom %s", i, count, shareDenom)
		ids = append(ids, id)
	}

	return ids
}

// assertSwapOutEntryPreservedAndPaused verifies the invariant that protects escrowed funds when a
// swap-out hits its first critical, unrecoverable failure: the pending request is still in the queue
// with the failure recorded, the vault is paused, the owner was not paid, and the escrowed shares
// remain on the vault account. This is the state a fixed processSwapOutJobs must leave behind so the
// request can be settled after unpause.
func (s *TestSuite) assertSwapOutEntryPreservedAndPaused(reqID uint64, vaultAddr, ownerAddr sdk.AccAddress, escrowedShares sdk.Coin, underlyingDenom string) {
	var entries []uint64
	err := s.k.PendingSwapOutQueue.Walk(s.ctx, func(_ int64, id uint64, _ sdk.AccAddress, _ types.PendingSwapOut) (bool, error) {
		entries = append(entries, id)
		return false, nil
	})
	s.Require().NoError(err, "walking the queue should not error")
	s.Require().Equal([]uint64{reqID}, entries, "request %d must remain queued after a critical failure", reqID)
	s.assertSwapOutRetryDeferred(reqID, 1)

	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should successfully get vault %s", vaultAddr)
	s.Require().NotNil(vault, "vault %s should not be nil", vaultAddr)
	s.Require().True(vault.Paused, "vault %s must be paused after a critical failure", vaultAddr)

	s.assertBalance(ownerAddr, underlyingDenom, sdkmath.ZeroInt())
	s.assertBalance(vaultAddr, escrowedShares.Denom, escrowedShares.Amount)
}

// assertSwapOutRetryDeferred asserts request reqID is still queued with the given failure count and
// has been re-keyed to the retry time that its id and count imply for the current block time.
func (s *TestSuite) assertSwapOutRetryDeferred(reqID uint64, expectedFailureCount uint32) types.PendingSwapOut {
	retryTime, req, err := s.k.PendingSwapOutQueue.GetByID(s.ctx, reqID)
	s.Require().NoError(err, "should find preserved request %d in the queue", reqID)
	s.Require().Equal(expectedFailureCount, req.FailureCount, "request %d should have recorded %d failed attempts", reqID, expectedFailureCount)

	expectedRetryTime := s.ctx.BlockTime().Unix() + s.k.TestAccessor_swapOutRetryDelay(reqID, expectedFailureCount)
	s.Require().Equal(expectedRetryTime, retryTime, "request %d should be re-keyed to the retry time implied by its backoff and jitter", reqID)

	return *req
}

// createMarkerMintCoinEvents builds the expected event sequence for minting
// marker coins and sending them to a recipient.
func createMarkerMintCoinEvents(markerModule, admin, recipient sdk.AccAddress, coin sdk.Coin) []sdk.Event {
	events := createReceiveCoinsEvents(markerModule.String(), sdk.NewCoins(coin).String())

	sendEvents := createSendCoinEvents(markerModule.String(), recipient.String(), sdk.NewCoins(coin).String())
	events = append(events, sendEvents...)

	// The specific marker mint event
	markerMintEvent := sdk.NewEvent("provenance.marker.v1.EventMarkerMint",
		sdk.NewAttribute("administrator", admin.String()),
		sdk.NewAttribute("amount", coin.Amount.String()),
		sdk.NewAttribute("denom", coin.Denom),
	)
	events = append(events, markerMintEvent)

	return events
}

// createBurnCoinEvents builds the expected bank events for burning coins from a
// module account.
func createBurnCoinEvents(burner, amount string) []sdk.Event {
	events := sdk.NewEventManager().Events()

	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeCoinSpent,
		sdk.NewAttribute(banktypes.AttributeKeySpender, burner),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))

	events = events.AppendEvent(sdk.NewEvent(
		banktypes.EventTypeCoinBurn,
		sdk.NewAttribute(banktypes.AttributeKeyBurner, burner),
		sdk.NewAttribute(sdk.AttributeKeyAmount, amount),
	))

	return events
}

// createMarkerWithdraw builds the expected event sequence for withdrawing shares
// from a marker to a recipient.
func createMarkerWithdraw(administrator, sender sdk.AccAddress, recipient sdk.AccAddress, shares sdk.Coin) []sdk.Event {
	events := createSendCoinEvents(sender.String(), recipient.String(), sdk.NewCoins(shares).String())

	// The specific marker withdraw event
	withdrawEvent := sdk.NewEvent("provenance.marker.v1.EventMarkerWithdraw",
		sdk.NewAttribute("administrator", administrator.String()),
		sdk.NewAttribute("coins", sdk.NewCoins(shares).String()),
		sdk.NewAttribute("denom", shares.Denom),
		sdk.NewAttribute("to_address", recipient.String()),
	)

	events = append(events, withdrawEvent)

	return events
}

// createMarkerBurn builds the expected event sequence for sending shares to the
// marker module and subsequently burning them.
func createMarkerBurn(admin, markerAddr sdk.AccAddress, shares sdk.Coin) []sdk.Event {
	markerModule := authtypes.NewModuleAddress(markertypes.ModuleName)
	events := createSendCoinEvents(markerAddr.String(), markerModule.String(), sdk.NewCoins(shares).String())

	burnEvents := createBurnCoinEvents(markerModule.String(), shares.String())
	events = append(events, burnEvents...)

	// The specific marker burn event
	markerBurnEvent := sdk.NewEvent("provenance.marker.v1.EventMarkerBurn",
		sdk.NewAttribute("administrator", admin.String()),
		sdk.NewAttribute("amount", shares.Amount.String()),
		sdk.NewAttribute("denom", shares.Denom),
	)
	events = append(events, markerBurnEvent)

	return events
}

// createSwapOutEvents builds the expected event sequence for a successful
// SwapOut request: escrow of shares followed by the module event.
func createSwapOutEvents(owner, vaultAddr sdk.AccAddress, assets, shares sdk.Coin) []sdk.Event {
	var allEvents []sdk.Event

	// 1. owner sends shares to vault address for escrow
	sendToMarkerEvents := createSendCoinEvents(owner.String(), vaultAddr.String(), shares.String())
	allEvents = append(allEvents, sendToMarkerEvents...)

	// 2. The vault's own SwapOut event
	swapOutEvent := sdk.NewEvent("provlabs.vault.v1.EventSwapOutRequested",
		sdk.NewAttribute("owner", owner.String()),
		sdk.NewAttribute("redeem_denom", assets.Denom),
		sdk.NewAttribute("request_id", "0"),
		sdk.NewAttribute("shares", shares.String()),
		sdk.NewAttribute("vault_address", vaultAddr.String()),
	)
	allEvents = append(allEvents, swapOutEvent)

	return allEvents
}

// createSwapInEvents builds the expected event sequence for a successful SwapIn:
// marker mint, withdraw to owner, underlying transfer in, and the module event.
func createSwapInEvents(owner, vaultAddr, markerAddr sdk.AccAddress, asset, shares sdk.Coin) []sdk.Event {
	var allEvents []sdk.Event

	markerModule := authtypes.NewModuleAddress(markertypes.ModuleName)
	mintEvents := createMarkerMintCoinEvents(markerModule, vaultAddr, markerAddr, shares)
	allEvents = append(allEvents, mintEvents...)

	withdrawEvents := createMarkerWithdraw(vaultAddr, markerAddr, owner, shares)
	allEvents = append(allEvents, withdrawEvents...)

	sendAssetEvents := createSendCoinEvents(owner.String(), markerAddr.String(), sdk.NewCoins(asset).String())
	allEvents = append(allEvents, sendAssetEvents...)

	swapInEvent := sdk.NewEvent("provlabs.vault.v1.EventSwapIn",
		sdk.NewAttribute("amount_in", asset.String()),
		sdk.NewAttribute("owner", owner.String()),
		sdk.NewAttribute("shares_received", shares.String()),
		sdk.NewAttribute("vault_address", vaultAddr.String()),
	)
	allEvents = append(allEvents, swapInEvent)

	return allEvents
}

// setupHeldAssetVault creates a single-denom vault (underlying + share) and gives it an
// external held asset: it registers the heldDenom marker, withdraws some to the admin, and
// seeds the vault's internal NAV pricing volume units of heldDenom at price units of the
// underlying asset. This models a vault that has acquired a non-underlying asset via
// settlement and prices it through the internal NAV chain, which is how the valuation engine
// values held assets under the single-denom design. heldDenom must differ from the underlying.
func (s *TestSuite) setupHeldAssetVault(underlyingDenom, shareDenom, heldDenom string, price, volume int64) *types.VaultAccount {
	vault := s.setupBaseVault(underlyingDenom, shareDenom)
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(heldDenom, 2_000_000), s.adminAddr)
	s.withdrawMarkerCoins(s.ctx, s.adminAddr, s.adminAddr, heldDenom, sdk.NewCoins(sdk.NewInt64Coin(heldDenom, 100_000)))
	s.setVaultNAV(vault, heldDenom, sdk.NewInt64Coin(underlyingDenom, price), volume)
	return vault
}

// fundPrincipal funds the vault's principal marker account, the store the valuation engine reads
// held balances from, and re-derives vault totals. For arranging state, not for asserting that a
// production path reported its own change. See sendCoinsBypass.
func (s *TestSuite) fundPrincipal(vault *types.VaultAccount, coins ...sdk.Coin) {
	funding := sdk.NewCoins(coins...)
	s.Require().NoError(FundAccount(s.ctx, s.simApp, vault.PrincipalMarkerAddress(), funding),
		"failed to fund the principal marker of vault %s with %s", vault.Address, funding)
}

// setupHeldNAVVault creates a live vault holding heldAmount of heldDenom at its principal
// marker, priced in the internal NAV table at price per volume units. The NAV entry is
// seeded through the keeper, which skips the msg server's pause requirement for repricing
// a held asset.
func (s *TestSuite) setupHeldNAVVault(underlyingDenom, shareDenom, heldDenom string, price sdk.Coin, volume, heldAmount int64) *types.VaultAccount {
	vault := s.setupBaseVault(underlyingDenom, shareDenom)
	s.requireSimpleMarker(heldDenom)
	if heldAmount > 0 {
		s.fundPrincipal(vault, sdk.NewInt64Coin(heldDenom, heldAmount))
	}
	s.setVaultNAV(vault, heldDenom, price, volume)
	return vault
}

// createLegacyVaultAccount stores a *types.VaultAccount directly via the
// AccountKeeper, bypassing keeper.CreateVault entirely. Use this in migration
// tests that need to simulate a pre-v2 vault in state: one that may still
// carry a payment denom that differs from its underlying asset. The caller is
// responsible for registering any markers the vault depends on (e.g. payment
// + underlying).
func (s *TestSuite) createLegacyVaultAccount(shareDenom, underlyingDenom, paymentDenom string) *types.VaultAccount {
	addr := types.GetVaultAddress(shareDenom)
	if paymentDenom == "" {
		paymentDenom = underlyingDenom
	}
	vault := &types.VaultAccount{
		BaseAccount:         authtypes.NewBaseAccountWithAddress(addr),
		Admin:               s.adminAddr.String(),
		NavAuthority:        s.adminAddr.String(),
		TotalShares:         sdk.NewCoin(shareDenom, sdkmath.ZeroInt()),
		UnderlyingAsset:     underlyingDenom,
		PaymentDenom:        paymentDenom,
		CurrentInterestRate: types.ZeroInterestRate,
		DesiredInterestRate: types.ZeroInterestRate,
	}
	acct := s.simApp.AccountKeeper.NewAccount(s.ctx, vault)
	vaultAcct, ok := acct.(*types.VaultAccount)
	s.Require().True(ok, "new account should return a *types.VaultAccount for a VaultAccount prototype")
	s.simApp.AccountKeeper.SetAccount(s.ctx, vaultAcct)
	return vaultAcct
}

// setupOversizedNAVVault builds a single-denom vault holding an external asset primed for
// the NAV overflow guard tests. It returns the vault, the suite keeper (fully wired, including
// the internal NAV table the valuation engine reads), the underlying denom, and the held-asset
// denom whose internal NAV the overflow tests overwrite with oversized price/volume via
// seedOversizedNAV.
func (s *TestSuite) setupOversizedNAVVault() (*types.VaultAccount, keeper.Keeper, string, string) {
	underlyingDenom := "uylds.fcc"
	heldDenom := "usdc"
	shareDenom := "vshare"
	vault := s.setupHeldAssetVault(underlyingDenom, shareDenom, heldDenom, 1, 2)
	return vault, s.k, underlyingDenom, heldDenom
}

// setVaultNAV seeds an Internal NAV entry on the given vault for denom, pricing
// volume units at price (which must be denominated in the vault's underlying
// asset). The entry is recorded under the admin signer used by the suite.
func (s *TestSuite) setVaultNAV(vault *types.VaultAccount, denom string, price sdk.Coin, volume int64) {
	nav := types.NewVaultNAV(denom, price, sdkmath.NewInt(volume), "test")
	s.Require().NoError(s.k.SetVaultNAV(s.ctx, vault, nav, s.adminAddr.String()),
		"should set internal NAV %s -> %s=%s/%d", denom, price.Denom, price.Amount, volume)
}

// pauseVault flips the paused flag on the stored vault account and persists it, without
// running the PauseVault handler. Tests that only need a vault to be in the paused state
// use this to stage it directly, leaving the handler's reconcile, balance snapshot, and
// queue teardown to the tests that actually exercise pausing.
func (s *TestSuite) pauseVault(vaultAddr sdk.AccAddress) *types.VaultAccount {
	return s.pauseVaultBy(vaultAddr, "", false)
}

// pauseVaultBy stages a paused vault carrying the attribution the PauseVault handler
// records: pausedBy is the initiating address, empty for an automatic pause, and forced
// marks a pause that waived the strict reconcile and valuation gate. RepriceVault
// gates its self-resume on both, so tests exercising that gate stage the pause here.
func (s *TestSuite) pauseVaultBy(vaultAddr sdk.AccAddress, pausedBy string, forced bool) *types.VaultAccount {
	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should get vault %s to pause it", vaultAddr)
	vault.Paused = true
	vault.PausedBy = pausedBy
	vault.PausedForced = forced
	s.Require().NoError(s.k.SetVaultAccount(s.ctx, vault), "should persist paused vault %s", vaultAddr)
	return vault
}

// accrualState is the interest and fee accrual state pauseVaultWithAccrualState writes onto a
// paused vault. An empty currentRate leaves the zero rate the pause set.
type accrualState struct {
	currentRate      string
	periodStart      int64
	periodTimeout    int64
	feePeriodStart   int64
	feePeriodTimeout int64
}

// pauseVaultWithAccrualState pauses a vault through the PauseVault handler, then writes accrual
// state onto it without validation and files the queue entries that state implies: a payout or fee
// timeout entry for a non-zero timeout, and payout verification membership for an open interest
// period with no timeout. It stages the paused vaults the paused-accrual invariant must catch.
func (s *TestSuite) pauseVaultWithAccrualState(vaultAddr sdk.AccAddress, forced bool, accrual accrualState) *types.VaultAccount {
	_, err := keeper.NewMsgServer(s.simApp.VaultKeeper).PauseVault(s.ctx, &types.MsgPauseVaultRequest{
		Authority:    s.adminAddr.String(),
		VaultAddress: vaultAddr.String(),
		Reason:       "staged pause",
		Force:        forced,
	})
	s.Require().NoError(err, "pausing vault %s with force=%t should succeed", vaultAddr, forced)

	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should get paused vault %s to stage its accrual state", vaultAddr)
	if accrual.currentRate != "" {
		vault.CurrentInterestRate = accrual.currentRate
		vault.DesiredInterestRate = accrual.currentRate
	}
	vault.PeriodStart = accrual.periodStart
	vault.PeriodTimeout = accrual.periodTimeout
	vault.FeePeriodStart = accrual.feePeriodStart
	vault.FeePeriodTimeout = accrual.feePeriodTimeout
	s.k.AuthKeeper.SetAccount(s.ctx, vault)

	if accrual.periodTimeout != 0 {
		s.Require().NoError(s.k.PayoutTimeoutQueue.Enqueue(s.ctx, accrual.periodTimeout, vaultAddr), "should enqueue payout timeout %d for vault %s", accrual.periodTimeout, vaultAddr)
	}
	if accrual.feePeriodTimeout != 0 {
		s.Require().NoError(s.k.FeeTimeoutQueue.Enqueue(s.ctx, accrual.feePeriodTimeout, vaultAddr), "should enqueue fee timeout %d for vault %s", accrual.feePeriodTimeout, vaultAddr)
	}
	if accrual.periodStart != 0 && accrual.periodTimeout == 0 {
		s.Require().NoError(s.k.PayoutVerificationSet.Set(s.ctx, vaultAddr), "should add vault %s to the payout verification set", vaultAddr)
	}
	return vault
}

// setNAVAuthority points the vault's NAV authority at a dedicated address, separating
// pricing from vault management the way a vault running an external pricing oracle does.
func (s *TestSuite) setNAVAuthority(vaultAddr sdk.AccAddress, authority string) *types.VaultAccount {
	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "should get vault %s to set its NAV authority", vaultAddr)
	vault.NavAuthority = authority
	s.Require().NoError(s.k.SetVaultAccount(s.ctx, vault), "should persist NAV authority %q on vault %s", authority, vaultAddr)
	return vault
}

// setupZeroNetTVVVault stages a live vault holding shares outstanding whose net TVV is zero.
// grossUnderlying is funded into the principal marker and outstandingFee is recorded as the
// AUM fee liability, so grossUnderlying=0 models the drained-principal route (FIND-029 route A)
// and outstandingFee >= grossUnderlying > 0 models the uncollectable-fee route (route B).
func (s *TestSuite) setupZeroNetTVVVault(underlyingDenom, shareDenom string, grossUnderlying, outstandingFee int64) *types.VaultAccount {
	vault := s.setupBaseVault(underlyingDenom, shareDenom)

	shares := sdk.NewCoin(shareDenom, utils.ShareScalar.MulRaw(1_000_000))
	s.Require().NoError(s.k.MarkerKeeper.MintCoin(s.ctx, vault.GetAddress(), shares),
		"minting %s should succeed for vault %s", shares, shareDenom)
	vault.TotalShares = shares
	vault.OutstandingAumFee = sdk.NewInt64Coin(underlyingDenom, outstandingFee)
	s.Require().NoError(s.k.SetVaultAccount(s.ctx, vault), "persisting zero-net-TVV vault %s should succeed", shareDenom)

	if grossUnderlying > 0 {
		s.fundPrincipal(vault, sdk.NewInt64Coin(underlyingDenom, grossUnderlying))
	}

	netTVV, err := s.k.GetNetTVV(s.ctx, *vault)
	s.Require().NoError(err, "computing net TVV for staged vault %s should succeed", shareDenom)
	s.Require().True(netTVV.IsZero(), "staged vault %s should have zero net TVV, got %s", shareDenom, netTVV)

	return vault
}

// bumpHeight increments the suite's context block height by 1.
func (s *TestSuite) bumpHeight() {
	s.ctx = s.ctx.WithBlockHeight(s.ctx.BlockHeight() + 1)
}

// oversizedNAVPrice returns a NAV price amount (2^200) large enough that
// multiplying it by a comparable balance exceeds the 256-bit sdkmath.Int
// ceiling. It models the attacker-controlled price the marker module does not
// bound, and exercises the SafeMul overflow guards on the valuation paths.
func oversizedNAVPrice() sdkmath.Int {
	return sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 200))
}

// maxValidNAVPrice returns the largest value an sdkmath.Int can hold (2^256-1).
// As a NAV price it converts a single unit of a denom to the maximum
// representable underlying value, leaving no headroom in the TVV accumulator so
// that any additional balance trips the SafeAdd overflow guard in
// GetTVV without the per-balance SafeMul overflowing first.
func maxValidNAVPrice() sdkmath.Int {
	return sdkmath.NewIntFromBigInt(new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)))
}

// seedOversizedNAV writes a NAV entry straight to the store, bypassing the MaxNAVComponentBits bound
// that now rejects these magnitudes. Oversized priceAmount trips the forward multiply, oversized
// volume the reverse.
func (s *TestSuite) seedOversizedNAV(vault *types.VaultAccount, navDenom, underlyingDenom string, priceAmount, volume sdkmath.Int) {
	nav := types.NewVaultNAV(navDenom, sdk.NewCoin(underlyingDenom, priceAmount), volume, "test-oversized")
	nav.UpdatedBlockHeight = s.ctx.BlockHeight()
	nav.UpdatedTime = s.ctx.BlockTime().UTC()
	s.Require().NoError(s.k.NAVs.Set(s.ctx, collections.Join(vault.GetAddress(), navDenom), nav),
		"should seed oversized internal NAV for %s priced %s/%s", navDenom, priceAmount, volume)
}

// seedShareNav writes a share-denom NAV onto the vault's principal marker, standing in for a mirror published by an earlier reconcile.
func (s *TestSuite) seedShareNav(vault *types.VaultAccount, price sdk.Coin, volume uint64) {
	marker, err := s.k.MarkerKeeper.GetMarker(s.ctx, vault.PrincipalMarkerAddress())
	s.Require().NoError(err, "should get principal marker for vault %s", vault.GetAddress())
	s.Require().NoError(
		s.k.MarkerKeeper.SetNetAssetValue(s.ctx, marker, markertypes.NetAssetValue{Price: price, Volume: volume}, types.ModuleName),
		"should seed share NAV %s/%d for vault %s", price, volume, vault.GetAddress(),
	)
}

// requireShareNav returns the marker's mirrored share-denom NAV, failing the test if none is published.
func (s *TestSuite) requireShareNav(vault *types.VaultAccount) markertypes.NetAssetValue {
	stored, err := s.k.MarkerKeeper.GetNetAssetValue(s.ctx, vault.TotalShares.Denom, vault.UnderlyingAsset)
	s.Require().NoError(err, "should read mirrored share NAV for vault %s", vault.GetAddress())
	s.Require().NotNil(stored, "a mirrored share NAV should be published for vault %s", vault.GetAddress())
	return *stored
}

// assertShareNavMirrorsNetTVV asserts the mirrored share NAV matches the reloaded vault's live net TVV and recorded share supply.
func (s *TestSuite) assertShareNavMirrorsNetTVV(vault *types.VaultAccount) {
	stored := s.requireShareNav(vault)
	netTVV, err := s.k.GetNetTVV(s.ctx, *vault)
	s.Require().NoError(err, "should compute live net TVV for vault %s", vault.GetAddress())

	s.Assert().Equal(netTVV.String(), stored.Price.Amount.String(),
		"mirrored share NAV price should equal live net TVV for vault %s", vault.GetAddress())
	s.Assert().Equal(vault.TotalShares.Amount.Uint64(), stored.Volume,
		"mirrored share NAV volume should equal the recorded share supply for vault %s", vault.GetAddress())
}

// accrualScenarioResult reports what a runSubUnitAccrualScenario run settled and the final
// carried remainders.
type accrualScenarioResult struct {
	markerDelta       sdkmath.Int
	vaultDelta        sdkmath.Int
	collectorDelta    sdkmath.Int
	interestRemainder string
	feeRemainder      string
}

// runSubUnitAccrualScenario provisions a fresh vault with legacy empty remainders and
// reconciles it windowCount times at windowSeconds intervals, returning the underlying-denom
// balance deltas and final remainders. It resets the suite, so each call is an independent
// scenario.
func (s *TestSuite) runSubUnitAccrualScenario(interestRate string, aumFeeBips uint32, windowSeconds int64, windowCount int) accrualScenarioResult {
	s.SetupTest()

	shareDenom := "vaultshares"
	underlying := sdk.NewInt64Coin("underlying", 100_000_000)
	totalShares := sdk.NewInt64Coin(shareDenom, 1_000_000_000)
	baseTime := time.Unix(1_700_000_000, 0)

	vaultAddr, vault := s.setupReconcileVault(interestRate, baseTime.Unix(), false, underlying, shareDenom, totalShares, baseTime)
	vault.AumFeeBips = aumFeeBips
	vault.InterestRemainder = ""
	vault.FeeRemainder = ""
	s.k.AuthKeeper.SetAccount(s.ctx, vault)

	collectorAddr := s.EnsureTechFeeAccount()
	markerAddr := markertypes.MustGetMarkerAddress(shareDenom)
	startMarker := s.simApp.BankKeeper.GetBalance(s.ctx, markerAddr, underlying.Denom).Amount
	startVault := s.simApp.BankKeeper.GetBalance(s.ctx, vaultAddr, underlying.Denom).Amount
	startCollector := s.simApp.BankKeeper.GetBalance(s.ctx, collectorAddr, underlying.Denom).Amount

	for i := 1; i <= windowCount; i++ {
		s.ctx = s.ctx.WithBlockTime(baseTime.Add(time.Duration(int64(i)*windowSeconds) * time.Second))
		v, err := s.k.GetVault(s.ctx, vaultAddr)
		s.Require().NoError(err, "failed to get vault %s before reconcile window %d", vaultAddr, i)
		s.Require().NoError(s.k.TestAccessor_reconcileVault(s.T(), s.ctx, v), "reconcile should succeed on window %d of %d", i, windowCount)
	}

	finalVault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "failed to get vault %s after the final reconcile window", vaultAddr)

	return accrualScenarioResult{
		markerDelta:       s.simApp.BankKeeper.GetBalance(s.ctx, markerAddr, underlying.Denom).Amount.Sub(startMarker),
		vaultDelta:        s.simApp.BankKeeper.GetBalance(s.ctx, vaultAddr, underlying.Denom).Amount.Sub(startVault),
		collectorDelta:    s.simApp.BankKeeper.GetBalance(s.ctx, collectorAddr, underlying.Denom).Amount.Sub(startCollector),
		interestRemainder: finalVault.InterestRemainder,
		feeRemainder:      finalVault.FeeRemainder,
	}
}

// setupReconcileVault initializes a vault with the provided parameters, including markers and funding.
func (s *TestSuite) setupReconcileVault(interestRate string, periodStartSeconds int64, paused bool, underlying sdk.Coin, shareDenom string, totalShares sdk.Coin, testBlockTime time.Time) (sdk.AccAddress, *types.VaultAccount) {
	s.requireAddFinalizeAndActivateMarker(underlying, s.adminAddr)
	vaultAddr := types.GetVaultAddress(shareDenom)
	_, err := s.k.CreateVault(s.ctx, &types.MsgCreateVaultRequest{
		Admin:           s.adminAddr.String(),
		ShareDenom:      shareDenom,
		UnderlyingAsset: underlying.Denom,
	})
	s.Require().NoError(err, "failed to create vault for share denom %s", shareDenom)

	vault, err := s.k.GetVault(s.ctx, vaultAddr)
	s.Require().NoError(err, "failed to get vault for address %s", vaultAddr.String())
	vault.CurrentInterestRate = interestRate
	vault.DesiredInterestRate = interestRate
	vault.PeriodStart = periodStartSeconds
	vault.FeePeriodStart = periodStartSeconds
	vault.Paused = paused
	vault.TotalShares = totalShares
	s.k.AuthKeeper.SetAccount(s.ctx, vault)

	err = FundAccount(s.ctx, s.simApp, vaultAddr, sdk.NewCoins(underlying))
	s.Require().NoError(err, "failed to fund vault account %s with %s", vaultAddr.String(), underlying.String())
	err = FundAccount(s.ctx, s.simApp, markertypes.MustGetMarkerAddress(shareDenom), sdk.NewCoins(underlying))
	s.Require().NoError(err, "failed to fund share marker account for denom %s with %s", shareDenom, underlying.String())

	s.ctx = s.ctx.WithBlockTime(testBlockTime)
	s.ctx = s.ctx.WithEventManager(sdk.NewEventManager())

	return vaultAddr, vault
}

// setupCappedVault creates a swap-in enabled vault whose principal holds principal units of the
// underlying at a 1:1 share price, with interest accruing at interestRate for accruedSeconds before
// the current block and the given MaxTotalValue. The vault reserves are funded with principal units
// so accrued interest can be paid on the next reconcile.
func (s *TestSuite) setupCappedVault(underlyingDenom, shareDenom string, principal int64, interestRate string, accruedSeconds int64, maxTotalValue string) *types.VaultAccount {
	blockTime := time.Unix(1_700_000_000, 0)
	totalShares := sdk.NewCoin(shareDenom, utils.ShareScalar.MulRaw(principal))
	_, vault := s.setupReconcileVault(interestRate, blockTime.Unix()-accruedSeconds, false, sdk.NewInt64Coin(underlyingDenom, principal), shareDenom, totalShares, blockTime)
	vault.SwapInEnabled = true
	vault.MaxTotalValue = maxTotalValue
	s.k.AuthKeeper.SetAccount(s.ctx, vault)
	return vault
}

// setupCappedHeldAssetVault creates a swap-in enabled vault whose principal holds principal units of
// a NAV-priced asset at par and no underlying, so negative interest has nothing to reclaim. Interest
// accrues at interestRate for accruedSeconds before the current block, and the vault carries the given MaxTotalValue.
func (s *TestSuite) setupCappedHeldAssetVault(underlyingDenom, shareDenom string, principal int64, interestRate string, accruedSeconds int64, maxTotalValue string) *types.VaultAccount {
	blockTime := time.Unix(1_700_000_000, 0)
	s.SetCtxBlockTime(blockTime)
	vault := s.setupHeldNAVVault(underlyingDenom, shareDenom, "held"+shareDenom, sdk.NewInt64Coin(underlyingDenom, principal), principal, principal)
	vault.CurrentInterestRate = interestRate
	vault.DesiredInterestRate = interestRate
	vault.PeriodStart = blockTime.Unix() - accruedSeconds
	vault.TotalShares = sdk.NewCoin(shareDenom, utils.ShareScalar.MulRaw(principal))
	vault.SwapInEnabled = true
	vault.MaxTotalValue = maxTotalValue
	s.k.AuthKeeper.SetAccount(s.ctx, vault)
	return vault
}

// setupBridgeVault creates and activates the underlying marker, creates a vault for
// the given share/underlying denoms, enables bridging to bridgeAddr, records the
// share supply-of-record via TotalShares, and persists the vault. It returns the
// stored vault account. Callers create and fund bridgeAddr themselves because the
// message under test usually needs the bridge address before this setup runs.
func (s *TestSuite) setupBridgeVault(underlying, share string, bridgeAddr sdk.AccAddress, totalShares sdkmath.Int) *types.VaultAccount {
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(underlying, 2_000_000), s.adminAddr)
	v, err := s.k.CreateVault(s.ctx, &types.MsgCreateVaultRequest{
		Admin:           s.adminAddr.String(),
		ShareDenom:      share,
		UnderlyingAsset: underlying,
	})
	s.Require().NoError(err, "setup: expected vault creation to succeed for share %s", share)
	v.BridgeEnabled = true
	v.BridgeAddress = bridgeAddr.String()
	v.TotalShares = sdk.NewCoin(share, totalShares)
	s.k.AuthKeeper.SetAccount(s.ctx, v)
	return v
}

// createBridgeMintSharesEventsExact returns the exact ordered events a successful
// BridgeMintShares emits: marker mint to the share marker, withdraw to the bridge,
// then the vault EventBridgeMintShares—suitable for strict equality checks in tests.
func createBridgeMintSharesEventsExact(vaultAddr, bridgeAddr sdk.AccAddress, shareDenom string, shares sdk.Coin) sdk.Events {
	markerAddr := markertypes.MustGetMarkerAddress(shareDenom)
	markerModuleAddr := authtypes.NewModuleAddress(markertypes.ModuleName)

	events := sdk.NewEventManager().Events()
	events = append(events, createMarkerMintCoinEvents(markerModuleAddr, vaultAddr, markerAddr, shares)...)
	events = append(events, createMarkerWithdraw(vaultAddr, markerAddr, bridgeAddr, shares)...)
	events = append(events, sdk.NewEvent(
		"provlabs.vault.v1.EventBridgeMintShares",
		sdk.NewAttribute("bridge", bridgeAddr.String()),
		sdk.NewAttribute("shares", shares.String()),
		sdk.NewAttribute("vault_address", vaultAddr.String()),
	))

	return events
}

// createMarkerSetNAV constructs the expected event emitted when a marker's NAV
func createMarkerSetNAV(shareDenom string, price sdk.Coin, source string, volume uint64) sdk.Event {
	return sdk.NewEvent(
		"provenance.marker.v1.EventSetNetAssetValue",
		sdk.NewAttribute("denom", shareDenom),
		sdk.NewAttribute("price", price.String()),
		sdk.NewAttribute("source", source),
		sdk.NewAttribute("volume", strconv.FormatUint(volume, 10)),
	)
}

// createReconcileEvents constructs the expected event sequence for a vault
// interest reconciliation, including any bank send events and the vault's
// own EventVaultReconcile.
func createReconcileEvents(vaultAddr, markerAddr sdk.AccAddress, interest, principle, principleAfter sdkmath.Int, denom, rate string, durations int64) []sdk.Event {
	var allEvents []sdk.Event

	r, err := sdkmath.LegacyNewDecFromStr(rate)
	if err != nil {
		panic(fmt.Sprintf("invalid rate %s: %v", rate, err))
	}
	var fromAddress string
	var toAddress string
	if r.IsNegative() {
		fromAddress = markerAddr.String()
		toAddress = vaultAddr.String()
	} else {
		fromAddress = vaultAddr.String()
		toAddress = markerAddr.String()
	}
	sendToMarkerEvents := createSendCoinEvents(fromAddress, toAddress, sdk.NewCoin(denom, interest.Abs()).String())
	allEvents = append(allEvents, sendToMarkerEvents...)
	interestEarned := sdk.Coin{Denom: denom, Amount: interest}
	reconcileEvent := sdk.NewEvent("provlabs.vault.v1.EventVaultReconcile",
		sdk.NewAttribute("interest_earned", interestEarned.String()),
		sdk.NewAttribute("principal_after", sdk.NewCoin(denom, principleAfter).String()),
		sdk.NewAttribute("principal_before", sdk.NewCoin(denom, principle).String()),
		sdk.NewAttribute("rate", rate),
		sdk.NewAttribute("time", fmt.Sprintf("%v", durations)),
		sdk.NewAttribute("vault_address", vaultAddr.String()),
	)
	allEvents = append(allEvents, reconcileEvent)
	return allEvents
}

func getAttribute(ev sdk.Event, key string) string {
	for _, attr := range ev.Attributes {
		if string(attr.Key) == key {
			return string(attr.Value)
		}
	}
	return ""
}

// expectedWithSimpleAPY calculates the total amount (principal + interest)
// using a simple APY formula.
func expectedWithSimpleAPY(baseAmt sdkmath.Int, rateStr string, seconds int64) (sdkmath.Int, error) {
	rateDec, err := sdkmath.LegacyNewDecFromStr(rateStr)
	if err != nil {
		return sdkmath.Int{}, err
	}
	durationDec := sdkmath.LegacyNewDec(seconds)
	secondsPerYearDec := sdkmath.LegacyNewDec(31536000)
	timeFraction := durationDec.Quo(secondsPerYearDec)
	interestDec := baseAmt.ToLegacyDec().Mul(rateDec).Mul(timeFraction)
	return baseAmt.Add(interestDec.TruncateInt()), nil
}

// createVaultFeeCollectedEvent constructs the expected EventVaultFeeCollected event.
func createVaultFeeCollectedEvent(vaultAddr sdk.AccAddress, aumSnapshot, collected, requested, outstanding, forfeited sdk.Coin, duration int64) sdk.Event {
	return sdk.NewEvent("provlabs.vault.v1.EventVaultFeeCollected",
		sdk.NewAttribute("aum_snapshot", aumSnapshot.String()),
		sdk.NewAttribute("collected_amount", collected.String()),
		sdk.NewAttribute("duration_seconds", fmt.Sprintf("%v", duration)),
		sdk.NewAttribute("forfeited_amount", forfeited.String()),
		sdk.NewAttribute("outstanding_amount", outstanding.String()),
		sdk.NewAttribute("requested_amount", requested.String()),
		sdk.NewAttribute("vault_address", vaultAddr.String()),
	)
}

// makeGenesisVaultAccount constructs a minimal VaultAccount for genesis state tests.
// Both the underlying asset and payment denom are set to underlying, and both interest
// rates are initialised to ZeroInterestRate. admin is assigned as both Admin and
// NavAuthority.
func makeGenesisVaultAccount(shareDenom, underlying, admin string) types.VaultAccount {
	vaultAddr := types.GetVaultAddress(shareDenom)
	return types.VaultAccount{
		BaseAccount:         authtypes.NewBaseAccountWithAddress(vaultAddr),
		Admin:               admin,
		NavAuthority:        admin,
		TotalShares:         sdk.NewInt64Coin(shareDenom, 0),
		UnderlyingAsset:     underlying,
		PaymentDenom:        underlying,
		CurrentInterestRate: types.ZeroInterestRate,
		DesiredInterestRate: types.ZeroInterestRate,
		OutstandingAumFee:   sdk.NewInt64Coin(underlying, 0),
	}
}

// buildSingleVaultGenesisState constructs a GenesisState containing one vault and the
// provided NAV entries without touching chain state. Use this to prepare a genesis
// payload for panic/validation tests where InitGenesis must not be called in advance.
func buildSingleVaultGenesisState(shareDenom, underlying, admin string, navs []types.VaultNAVEntry) *types.GenesisState {
	return &types.GenesisState{
		Params: types.DefaultParams(),
		Vaults: []types.VaultAccount{makeGenesisVaultAccount(shareDenom, underlying, admin)},
		Navs:   navs,
	}
}

// genesisPendingSwapOutLatestSequenceNumber is the pending swap-out sequence every
// genesis fixture built by buildSingleVaultPendingSwapOutGenesisState carries.
const genesisPendingSwapOutLatestSequenceNumber uint64 = 55

// buildSingleVaultPendingSwapOutGenesisState constructs a GenesisState containing one vault and the
// given pending swap-out queue entries without touching chain state. Use this to prepare a genesis
// payload for pending swap-out validation tests where InitGenesis must not be called in advance.
func buildSingleVaultPendingSwapOutGenesisState(shareDenom, underlying, admin string, entries ...types.PendingSwapOutQueueEntry) *types.GenesisState {
	return &types.GenesisState{
		Params: types.DefaultParams(),
		Vaults: []types.VaultAccount{makeGenesisVaultAccount(shareDenom, underlying, admin)},
		PendingSwapOutQueue: types.PendingSwapOutQueue{
			LatestSequenceNumber: genesisPendingSwapOutLatestSequenceNumber,
			Entries:              entries,
		},
	}
}

// setupVaultWithNavs builds a single-vault genesis state, initialises it via
// InitGenesis, and returns the genesis state for use in export assertions.
// Each NAV denom is registered as a marker first so the entries pass the
// marker-existence check enforced by InitGenesis.
func (s *TestSuite) setupVaultWithNavs(shareDenom, underlying, admin string, navs []types.VaultNAVEntry) *types.GenesisState {
	genesis := buildSingleVaultGenesisState(shareDenom, underlying, admin, navs)
	for _, entry := range navs {
		s.requireSimpleMarker(entry.Nav.Denom)
	}
	s.k.InitGenesis(s.ctx, genesis)
	return genesis
}

// findLastEventVaultPaused returns the most recent EventVaultPaused decoded from
// the context event manager, or nil when none has been emitted.
func (s *TestSuite) findLastEventVaultPaused() *types.EventVaultPaused {
	events := s.ctx.EventManager().Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != "provlabs.vault.v1.EventVaultPaused" {
			continue
		}
		msg, err := sdk.ParseTypedEvent(abci.Event(events[i]))
		s.Require().NoError(err, "parsing the EventVaultPaused typed event should succeed")
		paused, ok := msg.(*types.EventVaultPaused)
		s.Require().True(ok, "parsed event should be *EventVaultPaused")
		return paused
	}
	return nil
}

// findLastEventShareMarkerAdopted returns the most recent EventShareMarkerAdopted decoded from the
// context event manager, or nil when none has been emitted.
func (s *TestSuite) findLastEventShareMarkerAdopted() *types.EventShareMarkerAdopted {
	events := s.ctx.EventManager().Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != "provlabs.vault.v1.EventShareMarkerAdopted" {
			continue
		}
		msg, err := sdk.ParseTypedEvent(abci.Event(events[i]))
		s.Require().NoError(err, "parsing the EventShareMarkerAdopted typed event should succeed")
		adopted, ok := msg.(*types.EventShareMarkerAdopted)
		s.Require().True(ok, "parsed event should be *EventShareMarkerAdopted")
		return adopted
	}
	return nil
}

// newBaseAccount returns a numbered, unsaved base account at addr.
func (s *TestSuite) newBaseAccount(addr sdk.AccAddress) *authtypes.BaseAccount {
	baseAccount, ok := s.simApp.AccountKeeper.NewAccountWithAddress(s.ctx, addr).(*authtypes.BaseAccount)
	s.Require().True(ok, "new account at %s should be a base account", addr)
	return baseAccount
}

// setFundedVestingAccount stores vestingAccount and funds it with its original vesting coins, as
// MsgCreateVestingAccount does. It takes buildErr so a vesting account constructor can be passed directly.
func (s *TestSuite) setFundedVestingAccount(vestingAccount vestingexported.VestingAccount, buildErr error) {
	s.Require().NoError(buildErr, "failed to build vesting account")
	s.simApp.AccountKeeper.SetAccount(s.ctx, vestingAccount)
	s.Require().NoError(FundAccount(s.ctx, s.simApp, vestingAccount.GetAddress(), vestingAccount.GetOriginalVesting()),
		"failed to fund vesting account %s", vestingAccount.GetAddress())
}

// addProposedShareMarker creates a Proposed, deposit-protected coin marker for denom managed by manager, with delete
// access for manager plus grants, as an account sending MsgAddMarkerRequest could.
func (s *TestSuite) addProposedShareMarker(denom string, manager sdk.AccAddress, grants ...markertypes.AccessGrant) {
	s.Require().NoError(simulation.AddProposedShareMarker(s.ctx, s.simApp.MarkerKeeper, denom, manager, grants...), "failed to add proposed marker %s", denom)
}

// Denoms shared by the CreateVault squatting tests.
const (
	squattingShareDenom      = "jackthecat"
	squattingUnderlyingDenom = "uylds.fcc"
)

// requireSquattingUnderlyingMarker activates the underlying marker the CreateVault squatting tests
// share, with 1_000_000 supply managed by the suite admin.
func (s *TestSuite) requireSquattingUnderlyingMarker() {
	s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(squattingUnderlyingDenom, 1_000_000), s.adminAddr)
}

// expectedSettledInterest folds the vault's carried InterestRemainder into the interest accrued on
// principal over periodDuration, giving the whole units a reconcile settles.
func (s *TestSuite) expectedSettledInterest(vault *types.VaultAccount, principal sdk.Coin, periodDuration int64) sdkmath.Int {
	interestDec, err := interest.CalculateInterestEarnedDec(principal, vault.CurrentInterestRate, periodDuration)
	s.Require().NoError(err, "failed to calculate decimal interest for vault %s", vault.Address)
	carried, err := vault.InterestRemainderDec()
	s.Require().NoError(err, "failed to parse interest remainder %q for vault %s", vault.InterestRemainder, vault.Address)
	whole, _ := interest.FoldRemainder(interestDec, carried)
	return whole
}
