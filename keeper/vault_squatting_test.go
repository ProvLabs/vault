package keeper_test

import (
	sdkmath "cosmossdk.io/math"
	"cosmossdk.io/x/feegrant"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/provenance-io/provenance/x/marker"
	markerkeeper "github.com/provenance-io/provenance/x/marker/keeper"
	markertypes "github.com/provenance-io/provenance/x/marker/types"

	"github.com/provlabs/vault/keeper"
	"github.com/provlabs/vault/types"
)

// feeGrantInUseContextKey is the context key Provenance's ante handler sets while a fee grant pays a tx fee.
const feeGrantInUseContextKey = "pio-feegrant-in-use"

func (s *TestSuite) TestCreateVault_ExistingAccountAtVaultAddress() {
	vaultAddr := types.GetVaultAddress(squattingShareDenom)
	vaultAddressDust := sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 1))

	tests := []struct {
		name                string
		occupyVaultAddress  func()
		expectedErrContains string
		vaultExistsAlready  bool
	}{
		{
			name: "dust sent to the vault address, vault adopts the unused base account",
			occupyVaultAddress: func() {
				s.Require().NoError(FundAccount(s.ctx, s.simApp, vaultAddr, vaultAddressDust),
					"failed to send dust to vault address %s", vaultAddr)
			},
		},
		{
			name: "base account at the vault address has signed, creation rejected",
			occupyVaultAddress: func() {
				baseAccount := s.newBaseAccount(vaultAddr)
				s.Require().NoError(baseAccount.SetSequence(1), "failed to set sequence on base account %s", vaultAddr)
				s.simApp.AccountKeeper.SetAccount(s.ctx, baseAccount)
			},
			expectedErrContains: "is not an unused base or vesting account",
		},
		{
			name: "base account at the vault address has a public key, creation rejected",
			occupyVaultAddress: func() {
				baseAccount := s.newBaseAccount(vaultAddr)
				s.Require().NoError(baseAccount.SetPubKey(secp256k1.GenPrivKey().PubKey()), "failed to set pubkey on base account %s", vaultAddr)
				s.simApp.AccountKeeper.SetAccount(s.ctx, baseAccount)
			},
			expectedErrContains: "is not an unused base or vesting account",
		},
		{
			name: "continuous vesting account created at the vault address, vault adopts its account number",
			occupyVaultAddress: func() {
				s.setFundedVestingAccount(vestingtypes.NewContinuousVestingAccount(s.newBaseAccount(vaultAddr), vaultAddressDust, 0, 1_000))
			},
		},
		{
			name: "delayed vesting account created at the vault address, vault adopts its account number",
			occupyVaultAddress: func() {
				s.setFundedVestingAccount(vestingtypes.NewDelayedVestingAccount(s.newBaseAccount(vaultAddr), vaultAddressDust, 1_000))
			},
		},
		{
			name: "periodic vesting account created at the vault address, vault adopts its account number",
			occupyVaultAddress: func() {
				periods := vestingtypes.Periods{{Length: 1_000, Amount: vaultAddressDust}}
				s.setFundedVestingAccount(vestingtypes.NewPeriodicVestingAccount(s.newBaseAccount(vaultAddr), vaultAddressDust, 0, periods))
			},
		},
		{
			name: "permanent locked account created at the vault address, vault adopts its account number",
			occupyVaultAddress: func() {
				s.setFundedVestingAccount(vestingtypes.NewPermanentLockedAccount(s.newBaseAccount(vaultAddr), vaultAddressDust))
			},
		},
		{
			name: "vesting account at the vault address has signed, creation rejected",
			occupyVaultAddress: func() {
				vestingAccount, err := vestingtypes.NewDelayedVestingAccount(s.newBaseAccount(vaultAddr), vaultAddressDust, 1_000)
				s.Require().NoError(err, "failed to build vesting account at %s", vaultAddr)
				s.Require().NoError(vestingAccount.SetSequence(1), "failed to set sequence on vesting account %s", vaultAddr)
				s.setFundedVestingAccount(vestingAccount, nil)
			},
			expectedErrContains: "is not an unused base or vesting account",
		},
		{
			name: "vesting account at the vault address has delegations, creation rejected",
			occupyVaultAddress: func() {
				vestingAccount, err := vestingtypes.NewDelayedVestingAccount(s.newBaseAccount(vaultAddr), vaultAddressDust, 1_000)
				s.Require().NoError(err, "failed to build vesting account at %s", vaultAddr)
				vestingAccount.TrackDelegation(s.ctx.BlockTime(), vaultAddressDust, vaultAddressDust)
				s.setFundedVestingAccount(vestingAccount, nil)
			},
			expectedErrContains: "is not an unused base or vesting account",
		},
		{
			name: "module account at the vault address, creation rejected",
			occupyVaultAddress: func() {
				s.simApp.AccountKeeper.SetAccount(s.ctx, authtypes.NewModuleAccount(s.newBaseAccount(vaultAddr), "squatter"))
			},
			expectedErrContains: "is not an unused base or vesting account",
		},
		{
			name: "vault already exists for the share denom, creation rejected",
			occupyVaultAddress: func() {
				s.createSingleDenomVault(vaultAttrs{admin: s.adminAddr.String(), share: squattingShareDenom, underlying: squattingUnderlyingDenom})
			},
			expectedErrContains: "vault address already exists",
			vaultExistsAlready:  true,
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.requireSquattingUnderlyingMarker()
			tc.occupyVaultAddress()
			existingAccount := s.simApp.AccountKeeper.GetAccount(s.ctx, vaultAddr)
			s.Require().NotNil(existingAccount, "vault address %s should be occupied before CreateVault", vaultAddr)

			vault, err := s.k.CreateVault(s.ctx, vaultAttrs{admin: s.adminAddr.String(), share: squattingShareDenom, underlying: squattingUnderlyingDenom})

			if tc.expectedErrContains != "" {
				s.Require().ErrorContains(err, tc.expectedErrContains, "CreateVault should reject the account at vault address %s", vaultAddr)
				hasLookup, lookupErr := s.k.Vaults.Has(s.ctx, vaultAddr)
				s.Require().NoError(lookupErr, "failed to read vault lookup for %s", vaultAddr)
				s.Assert().Equal(tc.vaultExistsAlready, hasLookup, "vault lookup for %s should only exist for a vault created before the rejected call", vaultAddr)
				return
			}

			s.Require().NoError(err, "CreateVault should adopt the unused base account at %s", vaultAddr)
			s.Assert().Equal(existingAccount.GetAccountNumber(), vault.GetAccountNumber(), "adopted vault should keep the account number of the base account at %s", vaultAddr)
			s.assertBalance(vaultAddr, squattingUnderlyingDenom, sdkmath.NewInt(1))
			spendable := s.simApp.BankKeeper.SpendableCoins(s.ctx, vaultAddr)
			s.Assert().Equal(vaultAddressDust, spendable, "coins at vault address %s should be spendable once the vault replaces any vesting account", vaultAddr)
		})
	}
}

func (s *TestSuite) TestCreateVault_ExistingShareMarker() {
	attacker := s.CreateAndFundAccount(sdk.NewInt64Coin(squattingUnderlyingDenom, 1))
	shareMarkerAddr := markertypes.MustGetMarkerAddress(squattingShareDenom)
	signerAdminGrant := markertypes.AccessGrant{Address: s.adminAddr.String(), Permissions: markertypes.AccessList{markertypes.Access_Admin}}
	cancelAndDeleteAdminProposedMarker := func() {
		s.addProposedShareMarker(squattingShareDenom, s.adminAddr, signerAdminGrant)
		s.Require().NoError(s.simApp.MarkerKeeper.CancelMarker(s.ctx, s.adminAddr, squattingShareDenom), "failed to cancel marker %s", squattingShareDenom)
		s.Require().NoError(s.simApp.MarkerKeeper.DeleteMarker(s.ctx, s.adminAddr, squattingShareDenom), "failed to delete marker %s", squattingShareDenom)
	}

	tests := []struct {
		name                  string
		occupyShareMarker     func()
		runMarkerBeginBlocker bool
		expectedErrContains   string
	}{
		{
			name: "dust sent to the share marker address, creation succeeds",
			occupyShareMarker: func() {
				s.Require().NoError(FundAccount(s.ctx, s.simApp, shareMarkerAddr, sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 1))),
					"failed to send dust to share marker address %s", shareMarkerAddr)
			},
		},
		{
			name: "active marker created by another account, creation rejected",
			occupyShareMarker: func() {
				s.requireAddFinalizeAndActivateMarker(sdk.NewInt64Coin(squattingShareDenom, 1), attacker)
			},
			expectedErrContains: "already exists with status active",
		},
		{
			name: "finalized marker granting the signer admin access, creation rejected",
			occupyShareMarker: func() {
				s.addProposedShareMarker(squattingShareDenom, attacker, signerAdminGrant, markertypes.AccessGrant{Address: attacker.String(), Permissions: markertypes.AccessList{markertypes.Access_Mint}})
				s.Require().NoError(s.simApp.MarkerKeeper.FinalizeMarker(s.ctx, attacker, squattingShareDenom), "failed to finalize marker %s", squattingShareDenom)
			},
			expectedErrContains: "already exists with status finalized",
		},
		{
			name: "proposed marker granting the signer admin access without requiring deposit access, creation rejected",
			occupyShareMarker: func() {
				s.addProposedShareMarker(squattingShareDenom, attacker, signerAdminGrant)
				proposedMarker, err := s.simApp.MarkerKeeper.GetMarker(s.ctx, shareMarkerAddr)
				s.Require().NoError(err, "failed to get proposed share marker %s", squattingShareDenom)
				proposedMarker.SetRequireDepositAccess(false)
				s.Require().NoError(s.simApp.MarkerKeeper.SetMarker(s.ctx, proposedMarker), "failed to clear require deposit access on %s", squattingShareDenom)
			},
			expectedErrContains: "does not require deposit access",
		},
		{
			name: "proposed marker without admin access for the signer, creation rejected",
			occupyShareMarker: func() {
				s.addProposedShareMarker(squattingShareDenom, attacker)
			},
			expectedErrContains: "does not have admin access",
		},
		{
			name: "proposed marker granting admin access to another account, creation rejected",
			occupyShareMarker: func() {
				s.addProposedShareMarker(squattingShareDenom, attacker, markertypes.AccessGrant{Address: attacker.String(), Permissions: markertypes.AccessList{markertypes.Access_Admin}})
			},
			expectedErrContains: "does not have admin access",
		},
		{
			name: "proposed marker spoofing the vault as manager, creation rejected",
			occupyShareMarker: func() {
				s.addProposedShareMarker(squattingShareDenom, types.GetVaultAddress(squattingShareDenom))
			},
			expectedErrContains: "does not have admin access",
		},
		{
			name:                "marker cancelled and deleted in the same block, creation rejected until the marker is removed",
			occupyShareMarker:   cancelAndDeleteAdminProposedMarker,
			expectedErrContains: "already exists with status destroyed",
		},
		{
			name:                  "marker cancelled and deleted, then removed by the marker BeginBlocker, creation succeeds",
			occupyShareMarker:     cancelAndDeleteAdminProposedMarker,
			runMarkerBeginBlocker: true,
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.requireSquattingUnderlyingMarker()
			tc.occupyShareMarker()
			if tc.runMarkerBeginBlocker {
				marker.BeginBlocker(s.ctx, s.simApp.MarkerKeeper, s.simApp.BankKeeper)
			}

			_, err := s.k.CreateVault(s.ctx, vaultAttrs{admin: s.adminAddr.String(), share: squattingShareDenom, underlying: squattingUnderlyingDenom, authority: s.adminAddr.String()})

			if tc.expectedErrContains != "" {
				s.Require().ErrorContains(err, tc.expectedErrContains, "CreateVault should reject the existing share marker for %s", squattingShareDenom)
				return
			}
			s.Require().NoError(err, "CreateVault should succeed for share denom %s once nothing blocks its marker address %s", squattingShareDenom, shareMarkerAddr)
		})
	}
}

func (s *TestSuite) TestCreateVault_AdoptsProposedShareMarker() {
	vaultAddr := types.GetVaultAddress(squattingShareDenom)
	shareMarkerAddr := markertypes.MustGetMarkerAddress(squattingShareDenom)
	proposer := s.CreateAndFundAccount(sdk.NewInt64Coin(squattingUnderlyingDenom, 1))
	creatorNAVDenom := "usd"

	s.requireSquattingUnderlyingMarker()
	s.Require().NoError(FundAccount(s.ctx, s.simApp, shareMarkerAddr, sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 5))),
		"failed to send dust to share marker address %s", shareMarkerAddr)
	s.addProposedShareMarker(squattingShareDenom, proposer,
		markertypes.AccessGrant{Address: proposer.String(), Permissions: markertypes.AccessList{markertypes.Access_Mint, markertypes.Access_Burn, markertypes.Access_Deposit}},
		markertypes.AccessGrant{Address: s.adminAddr.String(), Permissions: markertypes.AccessList{markertypes.Access_Admin}},
	)
	proposedMarker, err := s.simApp.MarkerKeeper.GetMarker(s.ctx, shareMarkerAddr)
	s.Require().NoError(err, "failed to get proposed share marker %s", squattingShareDenom)
	s.Require().NoError(s.simApp.MarkerKeeper.SetNetAssetValue(s.ctx, proposedMarker, markertypes.NewNetAssetValue(sdk.NewInt64Coin(creatorNAVDenom, 1_000_000), 1), "test"),
		"failed to set creator net asset value on %s", squattingShareDenom)
	s.simApp.MarkerKeeper.AddSendDeny(s.ctx, shareMarkerAddr, proposer)
	s.Require().NoError(s.simApp.AttributeKeeper.SetAccountData(s.ctx, shareMarkerAddr.String(), "creator account data"),
		"failed to set creator account data on %s", shareMarkerAddr)

	vault, err := s.k.CreateVault(s.ctx, vaultAttrs{admin: proposer.String(), share: squattingShareDenom, underlying: squattingUnderlyingDenom, authority: s.adminAddr.String()})
	s.Require().NoError(err, "CreateVault should adopt the proposed share marker %s the signer administers", squattingShareDenom)

	adoptedMarker, err := s.simApp.MarkerKeeper.GetMarkerByDenomWithPerms(s.ctx, squattingShareDenom)
	s.Require().NoError(err, "share marker %s should exist after adoption", squattingShareDenom)
	s.Assert().Equal(proposedMarker.GetAccountNumber(), adoptedMarker.GetAccountNumber(), "adopted share marker should keep its account number")
	s.Assert().Equal(markertypes.StatusActive, adoptedMarker.GetStatus(), "adopted share marker should be active")
	s.Assert().Empty(adoptedMarker.GetManager(), "activation should clear the adopted share marker manager, as it does for a newly created vault marker")
	s.Assert().Equal(markertypes.MarkerType_Coin, adoptedMarker.GetMarkerType(), "adopted share marker should be a coin marker")
	s.Assert().True(adoptedMarker.RequiresDepositAccess(), "adopted share marker should require deposit access")
	s.Assert().False(adoptedMarker.HasGovernanceEnabled(), "adopted share marker should not allow governance control")
	s.Require().Len(adoptedMarker.GetAccessList(), 1, "adopted share marker should grant access to the vault only")
	for _, access := range []markertypes.Access{markertypes.Access_Mint, markertypes.Access_Burn, markertypes.Access_Withdraw, markertypes.Access_Deposit} {
		s.Assert().True(adoptedMarker.AddressHasAccess(vaultAddr, access), "vault %s should hold %s on adopted share marker", vaultAddr, access)
	}

	creatorNAVs := 0
	s.Require().NoError(s.simApp.MarkerKeeper.IterateNetAssetValues(s.ctx, shareMarkerAddr, func(nav markertypes.NetAssetValue) bool {
		if nav.Price.Denom == creatorNAVDenom {
			creatorNAVs++
		}
		return false
	}), "failed to iterate net asset values for %s", squattingShareDenom)
	s.Assert().Zero(creatorNAVs, "adoption should remove the creator's net asset values on %s", squattingShareDenom)
	s.Assert().False(s.simApp.MarkerKeeper.IsSendDeny(s.ctx, shareMarkerAddr, proposer), "adoption should clear the creator's send deny entries on %s", squattingShareDenom)
	accountData, err := s.simApp.AttributeKeeper.GetAccountData(s.ctx, shareMarkerAddr.String())
	s.Require().NoError(err, "failed to read account data for %s", shareMarkerAddr)
	s.Assert().Empty(accountData, "adoption should clear the creator's account data on %s", squattingShareDenom)

	adoptedEvent := s.findLastEventShareMarkerAdopted()
	s.Require().NotNil(adoptedEvent, "CreateVault should emit EventShareMarkerAdopted when it adopts %s", squattingShareDenom)
	s.Assert().Equal(types.EventShareMarkerAdopted{VaultAddress: vaultAddr.String(), ShareDenom: squattingShareDenom, Authority: s.adminAddr.String()}, *adoptedEvent,
		"EventShareMarkerAdopted should name the vault, share denom, and signer")

	s.assertBalance(shareMarkerAddr, squattingUnderlyingDenom, sdkmath.ZeroInt())
	s.assertBalance(vaultAddr, squattingUnderlyingDenom, sdkmath.NewInt(5))
	totalValue, err := s.k.TotalValues.Get(s.ctx, vault.GetAddress())
	s.Require().NoError(err, "total value should be materialized at creation for vault %s", vault.Address)
	s.Assert().True(totalValue.IsZero(), "underlying dust at the adopted share marker should move to reserves, not count as principal, got %s", totalValue)
}

func (s *TestSuite) TestMsgServer_CreateVault_ProposedShareMarkerSigner() {
	proposer := sdk.AccAddress("proposer____________")

	tests := []struct {
		name                string
		govOnly             bool
		adminGrantee        func() sdk.AccAddress
		signer              func() string
		expectedErrContains string
	}{
		{
			name:         "gov-only creation, governance holds admin access, marker adopted",
			govOnly:      true,
			adminGrantee: func() sdk.AccAddress { return s.k.GetAuthority() },
			signer:       func() string { return s.k.GetAuthorityString() },
		},
		{
			name:                "gov-only creation, only the proposer holds admin access, creation rejected",
			govOnly:             true,
			adminGrantee:        func() sdk.AccAddress { return proposer },
			signer:              func() string { return s.k.GetAuthorityString() },
			expectedErrContains: "does not have admin access",
		},
		{
			name:         "permissionless creation, proposer holds admin access and signs, marker adopted",
			adminGrantee: func() sdk.AccAddress { return proposer },
			signer:       func() string { return proposer.String() },
		},
		{
			name:                "permissionless creation, governance holds admin access but the proposer signs, creation rejected",
			adminGrantee:        func() sdk.AccAddress { return s.k.GetAuthority() },
			signer:              func() string { return proposer.String() },
			expectedErrContains: "does not have admin access",
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.SetGovOnlyVaultCreation(tc.govOnly)
			s.requireSquattingUnderlyingMarker()
			s.addProposedShareMarker(squattingShareDenom, proposer, markertypes.AccessGrant{Address: tc.adminGrantee().String(), Permissions: markertypes.AccessList{markertypes.Access_Admin}})

			_, err := keeper.NewMsgServer(s.simApp.VaultKeeper).CreateVault(s.ctx, &types.MsgCreateVaultRequest{
				Authority:       tc.signer(),
				Admin:           proposer.String(),
				ShareDenom:      squattingShareDenom,
				UnderlyingAsset: squattingUnderlyingDenom,
			})

			if tc.expectedErrContains != "" {
				s.Require().ErrorContains(err, tc.expectedErrContains, "CreateVault should not adopt proposed share marker %s", squattingShareDenom)
				shareMarker, getErr := s.simApp.MarkerKeeper.GetMarkerByDenom(s.ctx, squattingShareDenom)
				s.Require().NoError(getErr, "proposed share marker %s should still exist", squattingShareDenom)
				s.Assert().Equal(markertypes.StatusProposed, shareMarker.GetStatus(), "rejected CreateVault should leave share marker %s proposed", squattingShareDenom)
				return
			}
			s.Require().NoError(err, "CreateVault should adopt proposed share marker %s", squattingShareDenom)
			shareMarker, err := s.simApp.MarkerKeeper.GetMarkerByDenom(s.ctx, squattingShareDenom)
			s.Require().NoError(err, "share marker %s should exist after adoption", squattingShareDenom)
			s.Assert().Equal(markertypes.StatusActive, shareMarker.GetStatus(), "adopted share marker %s should be active", squattingShareDenom)
		})
	}
}

func (s *TestSuite) TestCreateVault_MovesPreexistingBalancesToVault() {
	heldDenom := "heldcoin"
	vaultAddr := types.GetVaultAddress(squattingShareDenom)
	shareMarkerAddr := markertypes.MustGetMarkerAddress(squattingShareDenom)

	tests := []struct {
		name                   string
		preexistingAtPrincipal sdk.Coins
		preexistingAtVault     sdk.Coins
		expectedVaultBalances  sdk.Coins
	}{
		{
			name:                  "nothing sent before creation, vault and principal start empty",
			expectedVaultBalances: sdk.NewCoins(),
		},
		{
			name:                   "underlying sent to the share marker address, moved to vault reserves",
			preexistingAtPrincipal: sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 5)),
			expectedVaultBalances:  sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 5)),
		},
		{
			name:                   "held denom sent to the share marker address, moved to the vault account and never counted",
			preexistingAtPrincipal: sdk.NewCoins(sdk.NewInt64Coin(heldDenom, 10)),
			expectedVaultBalances:  sdk.NewCoins(sdk.NewInt64Coin(heldDenom, 10)),
		},
		{
			name:                   "underlying and held denom sent to both addresses, all principal balances join the vault account",
			preexistingAtPrincipal: sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 5), sdk.NewInt64Coin(heldDenom, 10)),
			preexistingAtVault:     sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 2)),
			expectedVaultBalances:  sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 7), sdk.NewInt64Coin(heldDenom, 10)),
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.requireSquattingUnderlyingMarker()
			s.requireSimpleMarker(heldDenom)
			if !tc.preexistingAtPrincipal.IsZero() {
				s.Require().NoError(FundAccount(s.ctx, s.simApp, shareMarkerAddr, tc.preexistingAtPrincipal),
					"failed to send %s to share marker address %s", tc.preexistingAtPrincipal, shareMarkerAddr)
			}
			if !tc.preexistingAtVault.IsZero() {
				s.Require().NoError(FundAccount(s.ctx, s.simApp, vaultAddr, tc.preexistingAtVault),
					"failed to send %s to vault address %s", tc.preexistingAtVault, vaultAddr)
			}

			vault := s.createSingleDenomVault(vaultAttrs{admin: s.adminAddr.String(), share: squattingShareDenom, underlying: squattingUnderlyingDenom})

			s.Assert().True(s.simApp.BankKeeper.GetAllBalances(s.ctx, shareMarkerAddr).IsZero(),
				"principal %s should hold nothing after creation, got %s", shareMarkerAddr, s.simApp.BankKeeper.GetAllBalances(s.ctx, shareMarkerAddr))
			s.Assert().Equal(tc.expectedVaultBalances.String(), s.simApp.BankKeeper.GetAllBalances(s.ctx, vaultAddr).String(),
				"vault account %s should hold every balance sent to either address before creation", vaultAddr)
			totalAtCreation, err := s.k.TotalValues.Get(s.ctx, vault.GetAddress())
			s.Require().NoError(err, "total value should be materialized at creation for vault %s", vault.Address)
			s.Assert().True(totalAtCreation.IsZero(), "funds sent before creation should not count toward total value at creation, got %s", totalAtCreation)

			s.setVaultNAV(vault, heldDenom, sdk.NewInt64Coin(squattingUnderlyingDenom, 3), 1)

			totalOncePriced, err := s.k.TotalValues.Get(s.ctx, vault.GetAddress())
			s.Require().NoError(err, "total value should be readable after pricing %s for vault %s", heldDenom, vault.Address)
			s.Assert().True(totalOncePriced.IsZero(),
				"held denom moved off the principal should not count once priced, got %s", totalOncePriced)
			s.assertTotalValueMatchesWalk(vault.GetAddress(), "vault creation over a pre-funded principal")
		})
	}
}

func (s *TestSuite) TestCreateVault_AdoptedShareMarkerCannotPayFees() {
	shareMarkerAddr := markertypes.MustGetMarkerAddress(squattingShareDenom)
	proposer := s.CreateAndFundAccount(sdk.NewInt64Coin(squattingUnderlyingDenom, 1))
	grantee := s.CreateAndFundAccount(sdk.NewInt64Coin(squattingUnderlyingDenom, 1))
	principalFunds := sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 1_000))

	s.requireSquattingUnderlyingMarker()
	s.addProposedShareMarker(squattingShareDenom, proposer,
		markertypes.AccessGrant{Address: s.adminAddr.String(), Permissions: markertypes.AccessList{markertypes.Access_Admin}},
	)
	preAdoptionGrant, err := markertypes.NewMsgGrantAllowance(squattingShareDenom, s.adminAddr, grantee, &feegrant.BasicAllowance{})
	s.Require().NoError(err, "failed to build fee allowance from proposed share marker %s", squattingShareDenom)
	_, err = markerkeeper.NewMsgServerImpl(s.simApp.MarkerKeeper).GrantAllowance(s.ctx, preAdoptionGrant)
	s.Require().NoError(err, "the proposed share marker admin should be able to grant a fee allowance before adoption")

	vault, err := s.k.CreateVault(s.ctx, vaultAttrs{admin: proposer.String(), share: squattingShareDenom, underlying: squattingUnderlyingDenom, authority: s.adminAddr.String()})
	s.Require().NoError(err, "CreateVault should adopt the proposed share marker %s", squattingShareDenom)
	survivingAllowance, err := s.simApp.FeegrantKeeper.GetAllowance(s.ctx, shareMarkerAddr, grantee)
	s.Require().NoError(err, "failed to read the pre-adoption fee allowance from %s to %s", shareMarkerAddr, grantee)
	s.Require().NotNil(survivingAllowance, "the pre-adoption fee allowance should survive adoption, so the send restriction must block it")

	s.Require().NoError(FundAccount(s.ctx, s.simApp, shareMarkerAddr, principalFunds), "failed to fund vault principal %s", shareMarkerAddr)
	feePaymentCtx, _ := s.ctx.CacheContext()
	err = s.simApp.BankKeeper.SendCoinsFromAccountToModule(feePaymentCtx.WithValue(feeGrantInUseContextKey, true), shareMarkerAddr, authtypes.FeeCollectorName, sdk.NewCoins(sdk.NewInt64Coin(squattingUnderlyingDenom, 1)))
	s.Require().ErrorContains(err, "cannot pay fees from vault principal marker account",
		"a fee allowance from the adopted share marker of vault %s must not spend its principal", vault.Address)
	s.assertBalance(shareMarkerAddr, squattingUnderlyingDenom, principalFunds.AmountOf(squattingUnderlyingDenom))
}
