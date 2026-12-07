package types

import (
	context "context"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	attrtypes "github.com/provenance-io/provenance/x/attribute/types"
	"github.com/provenance-io/provenance/x/exchange"
	"github.com/provenance-io/provenance/x/marker/types"
	metadatatypes "github.com/provenance-io/provenance/x/metadata/types"
)

type MarkerKeeper interface {
	MintCoin(ctx sdk.Context, caller sdk.AccAddress, coin sdk.Coin) error
	BurnCoin(ctx sdk.Context, caller sdk.AccAddress, coin sdk.Coin) error
	AddFinalizeAndActivateMarker(ctx sdk.Context, marker types.MarkerAccountI) error
	FinalizeMarker(ctx sdk.Context, caller sdk.Address, denom string) error
	ActivateMarker(ctx sdk.Context, caller sdk.Address, denom string) error
	TransferCoin(ctx sdk.Context, from, to, admin sdk.AccAddress, amount sdk.Coin) error
	WithdrawCoins(ctx sdk.Context, caller sdk.AccAddress, recipient sdk.AccAddress, denom string, coins sdk.Coins) error
	GetMarker(ctx sdk.Context, address sdk.AccAddress) (types.MarkerAccountI, error)
	HasAccess(ctx sdk.Context, markerAddr, addr sdk.AccAddress, role types.Access) bool
	RemoveNetAssetValues(ctx sdk.Context, markerAddr sdk.AccAddress)
	ClearSendDeny(ctx sdk.Context, markerAddr sdk.AccAddress)
	GetMarkerByDenom(ctx sdk.Context, denom string) (types.MarkerAccountI, error)
	SetMarker(ctx sdk.Context, marker types.MarkerAccountI) error
	IsMarkerAccount(ctx sdk.Context, addr sdk.AccAddress) bool
	GetNetAssetValue(ctx sdk.Context, markerDenom, priceDenom string) (*types.NetAssetValue, error)
	SetNetAssetValue(ctx sdk.Context, marker types.MarkerAccountI, netAssetValue types.NetAssetValue, source string) error
	SendRestrictionFn(ctx context.Context, fromAddr, toAddr sdk.AccAddress, amt sdk.Coins) (sdk.AccAddress, error)
	IsSendDeny(ctx sdk.Context, markerAddr, senderAddr sdk.AccAddress) bool
	GetUnrestrictedDenomRegex(ctx sdk.Context) (regex string)
	GetMaxSupply(ctx sdk.Context) sdkmath.Int
}

// MetadataKeeper defines the subset of the Provenance metadata module keeper that the
// vault module relies on to confirm that a metadata value-owner denom (nft/<scope-id>)
// names a scope that actually exists. Such denoms are barred from being markers, so the
// metadata module is the only registry that can vouch for them.
type MetadataKeeper interface {
	GetScope(ctx sdk.Context, id metadatatypes.MetadataAddress) (metadatatypes.Scope, bool)
}

type AccountKeeper interface {
	NewAccount(context.Context, sdk.AccountI) sdk.AccountI
	NewAccountWithAddress(ctx context.Context, addr sdk.AccAddress) sdk.AccountI

	GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
	GetAllAccounts(ctx context.Context) []sdk.AccountI
	HasAccount(ctx context.Context, addr sdk.AccAddress) bool
	SetAccount(ctx context.Context, acc sdk.AccountI)

	GetModuleAddress(moduleName string) sdk.AccAddress
}

type BankKeeper interface {
	SendCoins(context context.Context, fromAddr sdk.AccAddress, toAddr sdk.AccAddress, amt sdk.Coins) error
	GetAllBalances(context context.Context, addr sdk.AccAddress) sdk.Coins
	GetBalance(context context.Context, addr sdk.AccAddress, denom string) sdk.Coin
	GetSupply(context context.Context, denom string) sdk.Coin
	MintCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
	SetDenomMetaData(context context.Context, denomMetaData banktypes.Metadata)
}

type NameKeeper interface {
	SetNameRecord(ctx sdk.Context, name string, addr sdk.AccAddress, restrict bool) error
	NameExists(ctx sdk.Context, name string) bool
}

type AttributeKeeper interface {
	SetAttribute(ctx sdk.Context, attr attrtypes.Attribute, owner sdk.AccAddress) error
	SetAccountData(ctx sdk.Context, addr string, value string) error
}

// ExchangeKeeper defines the subset of the Provenance exchange module keeper
// that the vault module relies on to settle peer-to-peer asset payments.
type ExchangeKeeper interface {
	GetPayment(ctx sdk.Context, source sdk.AccAddress, externalID string) (*exchange.Payment, error)
	AcceptPayment(ctx sdk.Context, payment *exchange.Payment) error
	RejectPayment(ctx sdk.Context, target, source sdk.AccAddress, externalID string) error
}

// ExchangeQueryServer defines the subset of the Provenance exchange module
// query server that the vault module relies on to list pending payments
// targeting a vault. Satisfy it with exchangekeeper.NewQueryServer.
type ExchangeQueryServer interface {
	GetPaymentsWithTarget(ctx context.Context, req *exchange.QueryGetPaymentsWithTargetRequest) (*exchange.QueryGetPaymentsWithTargetResponse, error)
}
