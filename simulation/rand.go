package simulation

import (
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"

	"github.com/provlabs/vault/keeper"
	"github.com/provlabs/vault/types"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
)

// zeroRate is the default decimal interest rate used when a vault has no rate set.
const zeroRate = "0.0"

// genRandomDenom generates a random unrestricted denom carrying the suffix that marks
// simulation-created global markers.
func genRandomDenom(r *rand.Rand, regex string) string {
	return randomUnrestrictedDenom(r, regex, VaultGlobalDenomSuffix)
}

// randomInt63 generates a random int64 between 0 and maxVal.
func randomInt63(r *rand.Rand, maxVal int64) (result int64) {
	if maxVal == 0 {
		return 0
	}
	return r.Int63n(maxVal)
}

// randomUnrestrictedDenom generates a random string for a denom based on the length constraints in the expression.
func randomUnrestrictedDenom(r *rand.Rand, unrestrictedDenomExp string, suffix string) string {
	exp := regexp.MustCompile(`\{(\d+),(\d+)\}`)
	matches := exp.FindStringSubmatch(unrestrictedDenomExp)
	if len(matches) != 3 {
		panic("expected two number as range expression in unrestricted denom expression")
	}
	minLen, _ := strconv.ParseInt(matches[1], 10, 32) // tail min
	maxLen, _ := strconv.ParseInt(matches[2], 10, 32) // tail max

	// choose tail length inclusively
	tailLen := randomInt63(r, (maxLen-minLen)+1) + minLen

	if int64(len(suffix)) > tailLen {
		panic("suffix too long for regex tail length")
	}
	midLen := int(tailLen) - len(suffix)

	letters := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

	var b strings.Builder
	b.Grow(1 + midLen + len(suffix))

	b.WriteByte(letters[r.Intn(len(letters))])

	if midLen > 0 {
		b.WriteString(simtypes.RandStringOfLength(r, midLen))
	}

	b.WriteString(suffix)

	return b.String()
}

// getRandomVault selects a random vault from all existing vaults.
func getRandomVault(r *rand.Rand, k keeper.Keeper, ctx sdk.Context) (*types.VaultAccount, error) {
	vaults, err := k.GetVaults(ctx)
	if err != nil {
		return nil, err
	}
	if len(vaults) == 0 {
		return nil, fmt.Errorf("no vaults found")
	}
	vaultAddr := vaults[r.Intn(len(vaults))]
	vault, err := k.GetVault(ctx, vaultAddr)
	if err != nil {
		return nil, err
	}
	if vault == nil {
		return nil, fmt.Errorf("received nil vault")
	}
	return vault, nil
}

// getRandomBridgedVault finds a random vault that has bridging enabled and the bridge address is a sim account.
func getRandomBridgedVault(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, accs []simtypes.Account, checkBalance bool) (types.VaultAccount, error) {
	addrs, err := k.GetVaults(sdk.UnwrapSDKContext(ctx))
	if err != nil {
		return types.VaultAccount{}, err
	}

	vaults := []types.VaultAccount{}
	for _, addr := range addrs {
		vault, err := k.GetVault(ctx, addr)
		if err != nil {
			continue
		}
		if vault == nil {
			continue
		}

		if vault.BridgeAddress != "" {
			addr, err := sdk.AccAddressFromBech32(vault.BridgeAddress)
			if err == nil {
				if _, found := simtypes.FindAccount(accs, addr); found {
					if checkBalance {
						balance := k.BankKeeper.GetBalance(ctx, addr, vault.GetTotalShares().Denom)
						if balance.IsPositive() {
							vaults = append(vaults, *vault)
						}
					} else {
						vaults = append(vaults, *vault)
					}
				}
			}
		}
	}

	if len(vaults) == 0 {
		return types.VaultAccount{}, fmt.Errorf("no vaults with bridge enabled and bridge account found")
	}

	return vaults[r.Intn(len(vaults))], nil
}

// getRandomDenom gets a random denomination from an account's balances that has a 'vx' suffix.
func getRandomDenom(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, acc simtypes.Account) (string, error) {
	balances := k.BankKeeper.GetAllBalances(sdk.UnwrapSDKContext(ctx), acc.Address)
	if balances.Empty() {
		return "", fmt.Errorf("account has no coins")
	}

	r.Shuffle(len(balances), func(i, j int) {
		balances[i], balances[j] = balances[j], balances[i]
	})

	for _, coin := range balances {
		if strings.HasSuffix(coin.Denom, VaultGlobalDenomSuffix) {
			return coin.Denom, nil
		}
	}

	return "", fmt.Errorf("account has no coins with a 'vx' suffix")
}

// getRandomInterestRate generates a random valid interest rate for a given vault.
func getRandomInterestRate(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vaultAddr sdk.AccAddress) (string, error) {
	vault, err := k.GetVault(ctx, vaultAddr)
	if err != nil {
		return "", err
	}
	if vault == nil {
		return "", fmt.Errorf("received nil vault")
	}

	minStr := vault.GetMinInterestRate()
	if minStr == "" {
		minStr = "-1.0"
	}
	minRate := math.LegacyMustNewDecFromStr(minStr)

	maxStr := vault.GetMaxInterestRate()
	if maxStr == "" {
		maxStr = "2.0"
	}
	maxRate := math.LegacyMustNewDecFromStr(maxStr)

	randomDec := simtypes.RandomDecAmount(r, maxRate.Sub(minRate))
	resultDec := minRate.Add(randomDec)

	return resultDec.String(), nil
}

// getRandomMinInterestRate generates a random valid minimum interest rate for a given vault.
func getRandomMinInterestRate(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vaultAddr sdk.AccAddress) (string, error) {
	vault, err := k.GetVault(ctx, vaultAddr)
	if err != nil {
		return "", err
	}
	if vault == nil {
		return "", fmt.Errorf("received nil vault")
	}

	// The lower bound for a new min interest rate can be the default -1.0
	lowerBound := math.LegacyMustNewDecFromStr("-1.0")

	// Get max rate
	maxStr := vault.GetMaxInterestRate()
	if maxStr == "" {
		maxStr = "2.0"
	}
	maxRate := math.LegacyMustNewDecFromStr(maxStr)

	// Get current rate
	currentStr := vault.GetCurrentInterestRate()
	if currentStr == "" {
		currentStr = zeroRate
	}
	currentRate := math.LegacyMustNewDecFromStr(currentStr)

	// Get desired rate
	desiredStr := vault.DesiredInterestRate
	if desiredStr == "" {
		desiredStr = zeroRate
	}
	desiredRate := math.LegacyMustNewDecFromStr(desiredStr)

	// The new upper bound is the minimum of current, desired, and max rates.
	upperBound := maxRate
	if currentRate.LT(upperBound) {
		upperBound = currentRate
	}
	if desiredRate.LT(upperBound) {
		upperBound = desiredRate
	}

	// Ensure the upper bound is not less than the lower bound
	if upperBound.LTE(lowerBound) {
		return lowerBound.String(), nil
	}

	// Generate a random rate between lowerBound and upperBound
	randomDec := simtypes.RandomDecAmount(r, upperBound.Sub(lowerBound))
	resultDec := lowerBound.Add(randomDec)

	return resultDec.String(), nil
}

// getRandomMaxInterestRate generates a random valid maximum interest rate for a given vault.
func getRandomMaxInterestRate(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vaultAddr sdk.AccAddress) (string, error) {
	vault, err := k.GetVault(ctx, vaultAddr)
	if err != nil {
		return "", err
	}
	if vault == nil {
		return "", fmt.Errorf("received nil vault")
	}

	// The upper bound for a new max interest rate can be the default 2.0
	upperBound := math.LegacyMustNewDecFromStr("2.0")

	// Get min rate
	minStr := vault.GetMinInterestRate()
	if minStr == "" {
		minStr = "-1.0"
	}
	minRate := math.LegacyMustNewDecFromStr(minStr)

	// Get current rate
	currentStr := vault.GetCurrentInterestRate()
	if currentStr == "" {
		currentStr = zeroRate
	}
	currentRate := math.LegacyMustNewDecFromStr(currentStr)

	// Get desired rate
	desiredStr := vault.DesiredInterestRate
	if desiredStr == "" {
		desiredStr = zeroRate
	}
	desiredRate := math.LegacyMustNewDecFromStr(desiredStr)

	// The new lower bound is the maximum of current, desired, and min rates.
	lowerBound := minRate
	if currentRate.GT(lowerBound) {
		lowerBound = currentRate
	}
	if desiredRate.GT(lowerBound) {
		lowerBound = desiredRate
	}

	// Ensure the upper bound is not less than the lower bound
	if upperBound.LTE(lowerBound) {
		return upperBound.String(), nil
	}

	// Generate a random rate between lowerBound and upperBound
	randomDec := simtypes.RandomDecAmount(r, upperBound.Sub(lowerBound))
	resultDec := lowerBound.Add(randomDec)

	return resultDec.String(), nil
}

// getRandomPendingSwapOut gets a random pending swap out request ID for a given vault.
func getRandomPendingSwapOut(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vaultAddr sdk.AccAddress) (uint64, error) {
	var swapIDs []uint64

	err := k.PendingSwapOutQueue.WalkByVault(sdk.UnwrapSDKContext(ctx), vaultAddr, func(_ int64, id uint64, _ types.PendingSwapOut) (stop bool, err error) {
		swapIDs = append(swapIDs, id)
		return false, nil
	})

	if err != nil {
		return 0, err
	}

	if len(swapIDs) == 0 {
		return 0, fmt.Errorf("no pending swap outs found for vault %s", vaultAddr.String())
	}

	// Pick a random swap ID from the collected list
	randomID := swapIDs[r.Intn(len(swapIDs))]

	return randomID, nil
}

// getRandomUnheldNAVDenom returns a denom the vault has priced in its internal NAV table but
// does not hold at its principal marker, which is the only kind of entry RemoveVaultNAV
// accepts. The walk stops at the first match in key order rather than sampling, so the
// choice stays deterministic across simulation replays.
func getRandomUnheldNAVDenom(k keeper.Keeper, ctx sdk.Context, vault *types.VaultAccount) (string, error) {
	principal := vault.PrincipalMarkerAddress()
	navRange := collections.NewPrefixedPairRange[sdk.AccAddress, string](vault.GetAddress())

	var found string
	err := k.NAVs.Walk(ctx, navRange, func(key collections.Pair[sdk.AccAddress, string], _ types.VaultNAV) (bool, error) {
		denom := key.K2()
		if k.BankKeeper.GetBalance(ctx, principal, denom).IsZero() {
			found = denom
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return "", fmt.Errorf("failed to walk internal NAV entries for vault %s: %w", vault.GetAddress(), err)
	}
	if found == "" {
		return "", fmt.Errorf("vault %s has no priced denom it does not hold", vault.GetAddress())
	}
	return found, nil
}

// getRandomExternalAssetDenom finds a global sim marker denom, held by one of the
// given accounts, that differs from the vault's underlying asset. Settlement
// operations trade an external asset against the vault's underlying, so a
// distinct denom is required.
func getRandomExternalAssetDenom(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, accs []simtypes.Account, underlying string) (string, error) {
	shuffled := make([]simtypes.Account, len(accs))
	copy(shuffled, accs)
	r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

	for _, acc := range shuffled {
		for _, coin := range k.BankKeeper.GetAllBalances(ctx, acc.Address) {
			if strings.HasSuffix(coin.Denom, VaultGlobalDenomSuffix) && coin.Denom != underlying {
				return coin.Denom, nil
			}
		}
	}
	return "", fmt.Errorf("no account holds a global marker denom distinct from underlying %q", underlying)
}

// getRandomMinSwapValue generates a random valid minimum swap value for a given vault.
func getRandomMinSwapValue(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vaultAddr sdk.AccAddress, isSwapIn bool) (string, error) {
	vault, err := k.GetVault(ctx, vaultAddr)
	if err != nil {
		return "", err
	}
	if vault == nil {
		return "", fmt.Errorf("received nil vault")
	}

	maxStr := vault.MaxSwapInValue
	if !isSwapIn {
		maxStr = vault.MaxSwapOutValue
	}

	upperBound := math.NewInt(1_000_000)
	if maxStr != "" {
		maxVal, ok := math.NewIntFromString(maxStr)
		if ok && !maxVal.IsZero() {
			upperBound = maxVal
		}
	}

	randomVal := simtypes.RandomAmount(r, upperBound)
	return randomVal.String(), nil
}

// getRandomMaxSwapValue generates a random valid maximum swap value for a given vault.
func getRandomMaxSwapValue(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vaultAddr sdk.AccAddress, isSwapIn bool) (string, error) {
	vault, err := k.GetVault(ctx, vaultAddr)
	if err != nil {
		return "", err
	}
	if vault == nil {
		return "", fmt.Errorf("received nil vault")
	}

	minStr := vault.MinSwapInValue
	if !isSwapIn {
		minStr = vault.MinSwapOutValue
	}

	lowerBound := math.ZeroInt()
	if minStr != "" {
		minVal, ok := math.NewIntFromString(minStr)
		if ok {
			lowerBound = minVal
		}
	}

	upperBound := lowerBound.Add(math.NewInt(2_000_000))
	randomVal := simtypes.RandomAmount(r, upperBound.Sub(lowerBound)).Add(lowerBound)
	if randomVal.IsZero() {
		randomVal = math.NewInt(1)
	}
	return randomVal.String(), nil
}

// getRandomMaxTotalValue returns either an empty cap or one above the vault's current net TVV,
// so the simulation exercises both capped and uncapped swap-ins without freezing deposits.
func getRandomMaxTotalValue(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, vault types.VaultAccount) (string, error) {
	if r.Intn(3) == 0 {
		return "", nil
	}
	tvv, err := k.GetNetTVV(ctx, vault)
	if err != nil {
		return "", err
	}
	headroom := simtypes.RandomAmount(r, math.NewInt(2_000_000)).Add(math.OneInt())
	return tvv.Add(headroom).String(), nil
}

// getRandomAccountWithDenom finds a random account from a list that has a positive balance of a given denomination.
func getRandomAccountWithDenom(r *rand.Rand, k keeper.Keeper, ctx sdk.Context, accs []simtypes.Account, denom string) (simtypes.Account, sdk.Coin, error) {
	r.Shuffle(len(accs), func(i, j int) {
		accs[i], accs[j] = accs[j], accs[i]
	})
	for _, acc := range accs {
		bal := k.BankKeeper.GetBalance(ctx, acc.Address, denom)
		if !bal.IsZero() {
			return acc, bal, nil
		}
	}

	return simtypes.Account{}, sdk.Coin{}, fmt.Errorf("no account has positive %s balance", denom)
}

// getRandomManagementAuthority returns a random management authority (admin or asset manager) for a given vault.
func getRandomManagementAuthority(r *rand.Rand, _ sdk.Context, vault *types.VaultAccount, accs []simtypes.Account) (simtypes.Account, error) {
	adminAddr, err := sdk.AccAddressFromBech32(vault.Admin)
	if err != nil {
		return simtypes.Account{}, err
	}

	authorityAddr := adminAddr
	if vault.AssetManager != "" && r.Intn(2) == 1 {
		if am, err := sdk.AccAddressFromBech32(vault.AssetManager); err == nil {
			authorityAddr = am
		}
	}

	authority, found := simtypes.FindAccount(accs, authorityAddr)
	if !found {
		return simtypes.Account{}, fmt.Errorf("authority account not found in simulation accounts")
	}

	return authority, nil
}
