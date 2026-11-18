package types

import (
	"errors"
	fmt "fmt"
	"strings"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/provenance-io/provenance/x/exchange"
)

const maxDenomMetadataDescriptionLength = 200

// MaxNAVSourceLength bounds the VaultNAV.source attribution string to keep
// per-entry state and emitted events from being inflated by an unbounded value.
const MaxNAVSourceLength = 200

// MaxNAVComponentBits bounds a NAV price amount and volume. Valuation multiplies a balance by the
// price, so an unbounded price makes total vault value overflow and stay underivable.
const MaxNAVComponentBits = 128

// MaxRepriceBatchSize bounds the NAV updates in one MsgRepriceVault. Each entry costs a
// balance read and two valuations, so the cap keeps a single message from being decoded and
// validated at unbounded cost before gas metering can charge for it. It is set well above a
// realistic book of priced positions.
const MaxRepriceBatchSize = 1_000

// MaxVaultNAVEntries bounds how many denoms a single vault may price. No metered path walks the
// table, so the cap is not a gas bound: it sizes the un-metered walks that remain — genesis
// import, the v2→v3 migration and the total-value invariant. A full table exceeds
// MaxRepriceBatchSize, so restating one spans two batches. See spec/02_state.md.
const MaxVaultNAVEntries = 2_000

// ValidateNAVComponentMagnitudes rejects a NAV price amount or volume that would overflow valuation.
// Genesis import skips such an entry rather than refusing to start, so this is checked separately.
func ValidateNAVComponentMagnitudes(price sdk.Coin, volume sdkmath.Int) error {
	if !price.Amount.IsNil() && price.Amount.BigInt().BitLen() > MaxNAVComponentBits {
		return fmt.Errorf("NAV price amount %s exceeds the maximum of %d bits", price.Amount, MaxNAVComponentBits)
	}
	if !volume.IsNil() && volume.BigInt().BitLen() > MaxNAVComponentBits {
		return fmt.Errorf("NAV volume %s exceeds the maximum of %d bits", volume, MaxNAVComponentBits)
	}
	return nil
}

// maxPauseReasonLength bounds the operator-supplied pause reason, which is
// persisted to vault state on every pause, to keep an unbounded value from
// inflating state.
const maxPauseReasonLength = 200

// AllRequestMsgs defines all the Msg*Request messages.
var AllRequestMsgs = []sdk.Msg{
	(*MsgCreateVaultRequest)(nil),
	(*MsgSetShareDenomMetadataRequest)(nil),
	(*MsgSwapInRequest)(nil),
	(*MsgSwapOutRequest)(nil),
	(*MsgUpdateMinInterestRateRequest)(nil),
	(*MsgUpdateMaxInterestRateRequest)(nil),
	(*MsgUpdateInterestRateRequest)(nil),
	(*MsgUpdateWithdrawalDelayRequest)(nil),
	(*MsgToggleSwapInRequest)(nil),
	(*MsgToggleSwapOutRequest)(nil),
	(*MsgDepositInterestFundsRequest)(nil),
	(*MsgWithdrawInterestFundsRequest)(nil),
	(*MsgDepositPrincipalFundsRequest)(nil),
	(*MsgWithdrawPrincipalFundsRequest)(nil),
	(*MsgExpeditePendingSwapOutRequest)(nil),
	(*MsgPauseVaultRequest)(nil),
	(*MsgUnpauseVaultRequest)(nil),
	(*MsgSetBridgeAddressRequest)(nil),
	(*MsgToggleBridgeRequest)(nil),
	(*MsgBridgeMintSharesRequest)(nil),
	(*MsgBridgeBurnSharesRequest)(nil),
	(*MsgSetAssetManagerRequest)(nil),
	(*MsgUpdateParamsRequest)(nil),
	(*MsgUpdateVaultAUMFeeBipsRequest)(nil),
	(*MsgUpdateMinSwapInValueRequest)(nil),
	(*MsgUpdateMinSwapOutValueRequest)(nil),
	(*MsgUpdateMaxSwapInValueRequest)(nil),
	(*MsgUpdateMaxSwapOutValueRequest)(nil),
	(*MsgUpdateMaxTotalValueRequest)(nil),
	(*MsgUpdateVaultNAVRequest)(nil),
	(*MsgRepriceVaultRequest)(nil),
	(*MsgRemoveVaultNAVRequest)(nil),
	(*MsgUpdateNAVAuthorityRequest)(nil),
	(*MsgAcceptAssetRequest)(nil),
	(*MsgRejectAssetRequest)(nil),
}

// ValidateBasic performs stateless validation on MsgCreateVaultRequest.
func (m MsgCreateVaultRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}

	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}

	if err := sdk.ValidateDenom(m.ShareDenom); err != nil {
		return fmt.Errorf("invalid share denom: %q: %w", m.ShareDenom, err)
	}

	if err := sdk.ValidateDenom(m.UnderlyingAsset); err != nil {
		return fmt.Errorf("invalid underlying asset: %q: %w", m.UnderlyingAsset, err)
	}

	if m.ShareDenom == m.UnderlyingAsset {
		return fmt.Errorf("share denom (%q) cannot equal underlying asset denom (%q)", m.ShareDenom, m.UnderlyingAsset)
	}

	if m.PaymentDenom != "" && m.PaymentDenom != m.UnderlyingAsset {
		return fmt.Errorf("payment denom is deprecated: vaults are single-denom, so payment denom (%q) must be empty or equal underlying asset (%q)", m.PaymentDenom, m.UnderlyingAsset)
	}

	if err := ValidateWithdrawalDelay(m.WithdrawalDelaySeconds); err != nil {
		return err
	}

	if err := ValidateSwapLimits(m.MinSwapInValue, m.MaxSwapInValue); err != nil {
		return fmt.Errorf("invalid swap-in limits: %w", err)
	}

	if err := ValidateSwapLimits(m.MinSwapOutValue, m.MaxSwapOutValue); err != nil {
		return fmt.Errorf("invalid swap-out limits: %w", err)
	}

	return nil
}

// ValidateBasic performs stateless validation on MsgSetShareDenomMetadataRequest.
func (m MsgSetShareDenomMetadataRequest) ValidateBasic() error {
	if len(m.VaultAddress) == 0 {
		return errors.New("invalid set denom metadata request: vault address cannot be empty")
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid set denom metadata request: vault address must be a bech32 address string: %w", err)
	}
	if len(m.Admin) == 0 {
		return errors.New("invalid set denom metadata request: administrator cannot be empty")
	}
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid set denom metadata request: administrator must be a bech32 address string: %w", err)
	}
	if err := ValidateDenomMetadataBasic(m.Metadata); err != nil {
		return fmt.Errorf("invalid set denom metadata request: %w", err)
	}
	return nil
}

// ValidateDenomMetadataBasic performs lightweight, display-oriented validation of
// denomination metadata used for vault share tokens. Unlike the Marker Module it intentionally avoids
// the strict SI-prefix and denom-root checks applied to on-chain currency
// metadata, allowing vault administrators flexibility in naming and formatting.
//
// This function verifies only that:
//   - Base and Display fields are non-empty (after trimming whitespace)
//   - Description length does not exceed maxDenomMetadataDescriptionLength
//
// It does not enforce full denom syntax or unit relationships, since share
// metadata may include arbitrary display names, symbols, or localized text.
func ValidateDenomMetadataBasic(md banktypes.Metadata) error {
	if strings.TrimSpace(md.Base) == "" {
		return errors.New("denom metadata base cannot be empty")
	}
	if strings.TrimSpace(md.Display) == "" {
		return errors.New("denom metadata display cannot be empty")
	}
	if len(md.Description) > maxDenomMetadataDescriptionLength {
		return fmt.Errorf("denom metadata description too long (expected <= %d, actual: %d)", maxDenomMetadataDescriptionLength, len(md.Description))
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgSwapInRequest.
func (m MsgSwapInRequest) ValidateBasic() error {
	_, err := sdk.AccAddressFromBech32(m.VaultAddress)
	if err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	_, err = sdk.AccAddressFromBech32(m.Owner)
	if err != nil {
		return fmt.Errorf("invalid owner address: %q: %w", m.Owner, err)
	}

	err = m.Assets.Validate()
	if err != nil {
		return fmt.Errorf("invalid assets coin %v: %w", m.Assets, err)
	}

	if !m.Assets.Amount.GT(sdkmath.NewInt(0)) {
		return fmt.Errorf("invalid amount: assets %s must be greater than zero", m.Assets.Denom)
	}

	return nil
}

// ValidateBasic performs stateless validation on MsgSwapOutRequest.
func (m MsgSwapOutRequest) ValidateBasic() error {
	_, err := sdk.AccAddressFromBech32(m.VaultAddress)
	if err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	_, err = sdk.AccAddressFromBech32(m.Owner)
	if err != nil {
		return fmt.Errorf("invalid owner address: %q: %w", m.Owner, err)
	}

	err = m.Assets.Validate()
	if err != nil {
		return fmt.Errorf("invalid assets coin %v: %w", m.Assets, err)
	}

	if !m.Assets.Amount.GT(sdkmath.NewInt(0)) {
		return fmt.Errorf("invalid amount: assets %s must be greater than zero", m.Assets.Denom)
	}

	if m.RedeemDenom != "" {
		if err := sdk.ValidateDenom(m.RedeemDenom); err != nil {
			return fmt.Errorf("invalid redeem denom: %w", err)
		}
	}

	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMinInterestRateRequest.
func (m MsgUpdateMinInterestRateRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if m.MinRate != "" {
		if err := ValidateDecStringLength("min rate", m.MinRate); err != nil {
			return err
		}
		if _, err := sdkmath.LegacyNewDecFromStr(m.MinRate); err != nil {
			return fmt.Errorf("invalid min rate: %q: %w", m.MinRate, err)
		}
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMaxInterestRateRequest.
func (m MsgUpdateMaxInterestRateRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if m.MaxRate != "" {
		if err := ValidateDecStringLength("max rate", m.MaxRate); err != nil {
			return err
		}
		if _, err := sdkmath.LegacyNewDecFromStr(m.MaxRate); err != nil {
			return fmt.Errorf("invalid max rate: %q: %w", m.MaxRate, err)
		}
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateInterestRateRequest.
func (m MsgUpdateInterestRateRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateDecStringLength("interest rate", m.NewRate); err != nil {
		return err
	}
	if _, err := sdkmath.LegacyNewDecFromStr(m.NewRate); err != nil {
		return fmt.Errorf("invalid interest rate: %q: %w", m.NewRate, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateWithdrawalDelayRequest.
func (m MsgUpdateWithdrawalDelayRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateWithdrawalDelay(m.WithdrawalDelaySeconds); err != nil {
		return err
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgToggleSwapInRequest.
func (m MsgToggleSwapInRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgToggleSwapOutRequest.
func (m MsgToggleSwapOutRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgDepositInterestFundsRequest.
func (m MsgDepositInterestFundsRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Amount.Validate(); err != nil {
		return fmt.Errorf("invalid deposit amount: %w", err)
	}
	if !m.Amount.Amount.IsPositive() {
		return fmt.Errorf("deposit amount must be greater than zero")
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgWithdrawInterestFundsRequest.
func (m MsgWithdrawInterestFundsRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Amount.Validate(); err != nil {
		return fmt.Errorf("invalid withdrawal amount: %w", err)
	}
	if !m.Amount.Amount.IsPositive() {
		return fmt.Errorf("withdrawal amount must be greater than zero")
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgDepositPrincipalFundsRequest.
func (m MsgDepositPrincipalFundsRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Amount.Validate(); err != nil {
		return fmt.Errorf("invalid deposit amount: %w", err)
	}
	if !m.Amount.Amount.IsPositive() {
		return fmt.Errorf("deposit amount must be greater than zero")
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgWithdrawPrincipalFundsRequest.
func (m MsgWithdrawPrincipalFundsRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Amount.Validate(); err != nil {
		return fmt.Errorf("invalid withdrawal amount: %w", err)
	}
	if !m.Amount.Amount.IsPositive() {
		return fmt.Errorf("withdrawal amount must be greater than zero")
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgExpeditePendingSwapOutRequest.
func (m MsgExpeditePendingSwapOutRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgPauseVaultRequest.
func (m MsgPauseVaultRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if m.Reason == "" {
		return fmt.Errorf("reason cannot be empty")
	}
	if len(m.Reason) > maxPauseReasonLength {
		return fmt.Errorf("reason too long (expected <= %d, actual: %d)", maxPauseReasonLength, len(m.Reason))
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUnpauseVaultRequest.
func (m MsgUnpauseVaultRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgSetBridgeAddressRequest.
func (m MsgSetBridgeAddressRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.BridgeAddress); err != nil {
		return fmt.Errorf("invalid bridge address: %q: %w", m.BridgeAddress, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgToggleBridgeRequest.
func (m MsgToggleBridgeRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgBridgeMintSharesRequest.
func (m MsgBridgeMintSharesRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Bridge); err != nil {
		return fmt.Errorf("invalid bridge address: %q: %w", m.Bridge, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Shares.Validate(); err != nil {
		return fmt.Errorf("invalid shares coin %v: %w", m.Shares, err)
	}
	if !m.Shares.Amount.IsPositive() {
		return fmt.Errorf("shares amount must be greater than zero")
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgBridgeBurnSharesRequest.
func (m MsgBridgeBurnSharesRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Bridge); err != nil {
		return fmt.Errorf("invalid bridge address: %q: %w", m.Bridge, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Shares.Validate(); err != nil {
		return fmt.Errorf("invalid shares coin %v: %w", m.Shares, err)
	}
	if !m.Shares.Amount.IsPositive() {
		return fmt.Errorf("shares amount must be greater than zero")
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgSetAssetManagerRequest.
func (m MsgSetAssetManagerRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Admin); err != nil {
		return fmt.Errorf("invalid admin address: %q: %w", m.Admin, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if m.AssetManager == "" {
		return nil
	}
	if _, err := sdk.AccAddressFromBech32(m.AssetManager); err != nil {
		return fmt.Errorf("invalid asset manager address: %q: %w", m.AssetManager, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateParamsRequest.
func (m MsgUpdateParamsRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if err := m.Params.Validate(); err != nil {
		return fmt.Errorf("invalid params for MsgUpdateParamsRequest: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateVaultAUMFeeBipsRequest.
func (m MsgUpdateVaultAUMFeeBipsRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if m.AumFeeBips > AbsoluteMaxAumFeeBips {
		return fmt.Errorf("invalid AUM fee bips: %d (max %d)", m.AumFeeBips, AbsoluteMaxAumFeeBips)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMinSwapInValueRequest.
func (m MsgUpdateMinSwapInValueRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateSwapLimits(m.MinSwapInValue, ""); err != nil {
		return fmt.Errorf("invalid swap-in limits: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMinSwapOutValueRequest.
func (m MsgUpdateMinSwapOutValueRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateSwapLimits(m.MinSwapOutValue, ""); err != nil {
		return fmt.Errorf("invalid swap-out limits: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMaxSwapInValueRequest.
func (m MsgUpdateMaxSwapInValueRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateSwapLimits("", m.MaxSwapInValue); err != nil {
		return fmt.Errorf("invalid swap-in limits: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMaxSwapOutValueRequest.
func (m MsgUpdateMaxSwapOutValueRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateSwapLimits("", m.MaxSwapOutValue); err != nil {
		return fmt.Errorf("invalid swap-out limits: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateMaxTotalValueRequest.
func (m MsgUpdateMaxTotalValueRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := ValidateSwapLimits("", m.MaxTotalValue); err != nil {
		return fmt.Errorf("invalid max total value: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateVaultNAVRequest. A
// zero price is permitted here so a held, non-accepted asset can be written down
// to zero (negative amounts are still rejected by Price.Validate); the stricter
// "must be positive" rule for accepted denoms is stateful and enforced by the
// keeper in validateVaultNAVFields.
func (m MsgUpdateVaultNAVRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Signer); err != nil {
		return fmt.Errorf("invalid signer address: %q: %w", m.Signer, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := sdk.ValidateDenom(m.Denom); err != nil {
		return fmt.Errorf("invalid denom: %q: %w", m.Denom, err)
	}
	if err := m.Price.Validate(); err != nil {
		return fmt.Errorf("invalid price coin %v: %w", m.Price, err)
	}
	if m.Denom == m.Price.Denom {
		return fmt.Errorf("NAV denom %q and price denom must differ", m.Denom)
	}
	if m.Volume.IsNil() || !m.Volume.IsPositive() {
		return fmt.Errorf("volume must be positive")
	}
	if err := ValidateNAVComponentMagnitudes(m.Price, m.Volume); err != nil {
		return err
	}
	if len(m.Source) > MaxNAVSourceLength {
		return fmt.Errorf("source too long (expected <= %d, actual: %d)", MaxNAVSourceLength, len(m.Source))
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgRepriceVaultRequest. Whether the
// vault is paused, and by whom, is stateful and enforced by the keeper.
func (m MsgRepriceVaultRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Signer); err != nil {
		return fmt.Errorf("invalid signer address: %q: %w", m.Signer, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if len(m.Navs) == 0 {
		return fmt.Errorf("at least one NAV update is required")
	}
	if len(m.Navs) > MaxRepriceBatchSize {
		return fmt.Errorf("too many NAV updates (expected <= %d, actual: %d)", MaxRepriceBatchSize, len(m.Navs))
	}
	seen := make(map[string]struct{}, len(m.Navs))
	for i, nav := range m.Navs {
		if err := nav.Validate(); err != nil {
			return fmt.Errorf("invalid NAV update at index %d: %w", i, err)
		}
		if _, duplicate := seen[nav.Denom]; duplicate {
			return fmt.Errorf("duplicate NAV update for denom %q at index %d", nav.Denom, i)
		}
		seen[nav.Denom] = struct{}{}
	}
	return nil
}

// Validate performs stateless validation on a single NAVUpdate within a reprice batch.
func (n NAVUpdate) Validate() error {
	if err := sdk.ValidateDenom(n.Denom); err != nil {
		return fmt.Errorf("invalid denom: %q: %w", n.Denom, err)
	}
	if err := n.Price.Validate(); err != nil {
		return fmt.Errorf("invalid price coin %v: %w", n.Price, err)
	}
	if n.Denom == n.Price.Denom {
		return fmt.Errorf("NAV denom %q and price denom must differ", n.Denom)
	}
	if n.Volume.IsNil() || !n.Volume.IsPositive() {
		return fmt.Errorf("volume must be positive")
	}
	if err := ValidateNAVComponentMagnitudes(n.Price, n.Volume); err != nil {
		return err
	}
	if len(n.Source) > MaxNAVSourceLength {
		return fmt.Errorf("source too long (expected <= %d, actual: %d)", MaxNAVSourceLength, len(n.Source))
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgRemoveVaultNAVRequest. Whether
// the entry exists, and whether the vault has stopped holding the denom, are stateful
// and enforced by the keeper.
func (m MsgRemoveVaultNAVRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Signer); err != nil {
		return fmt.Errorf("invalid signer address: %q: %w", m.Signer, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := sdk.ValidateDenom(m.Denom); err != nil {
		return fmt.Errorf("invalid denom: %q: %w", m.Denom, err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgUpdateNAVAuthorityRequest.
func (m MsgUpdateNAVAuthorityRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Signer); err != nil {
		return fmt.Errorf("invalid signer address: %q: %w", m.Signer, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if m.NewAuthority != "" {
		if _, err := sdk.AccAddressFromBech32(m.NewAuthority); err != nil {
			return fmt.Errorf("invalid new authority address: %q: %w", m.NewAuthority, err)
		}
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgAcceptAssetRequest.
func (m MsgAcceptAssetRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if err := m.Payment.Validate(); err != nil {
		return fmt.Errorf("invalid payment: %w", err)
	}
	return nil
}

// ValidateBasic performs stateless validation on MsgRejectAssetRequest.
func (m MsgRejectAssetRequest) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Authority); err != nil {
		return fmt.Errorf("invalid authority address: %q: %w", m.Authority, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.VaultAddress); err != nil {
		return fmt.Errorf("invalid vault address: %q: %w", m.VaultAddress, err)
	}
	if _, err := sdk.AccAddressFromBech32(m.Source); err != nil {
		return fmt.Errorf("invalid source address: %q: %w", m.Source, err)
	}
	if err := exchange.ValidateExternalID(m.ExternalId); err != nil {
		return fmt.Errorf("invalid external id: %w", err)
	}
	return nil
}
