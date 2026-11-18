package simulation

import (
	"encoding/json"
	"fmt"

	"github.com/provlabs/vault/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
)

// RandomizedGenState generates a random GenesisState for the vault module
func RandomizedGenState(simState *module.SimulationState) {
	var techFeeAddr sdk.AccAddress
	if len(simState.Accounts) > 0 {
		techFeeAddr = simState.Accounts[simState.Rand.Intn(len(simState.Accounts))].Address
	}

	maxAumFeeBips := uint32(simState.Rand.Intn(1001))
	vaultGenesis := types.GenesisState{
		Vaults:              []types.VaultAccount{},
		PayoutTimeoutQueue:  []types.QueueEntry{},
		PendingSwapOutQueue: types.PendingSwapOutQueue{},
		Params: types.Params{
			TechFeeAddress:       techFeeAddr.String(),
			DefaultAumFeeBips:    uint32(simState.Rand.Intn(int(maxAumFeeBips) + 1)),
			GovOnlyVaultCreation: simState.Rand.Intn(2) == 0,
			MaxAumFeeBips:        maxAumFeeBips,
		},
	}

	bz, err := json.MarshalIndent(&vaultGenesis, "", " ")
	if err != nil {
		panic(err)
	}
	fmt.Printf("Selected randomly generated vault parameters: %s\n", bz)

	simState.GenState[types.ModuleName] = simState.Cdc.MustMarshalJSON(&vaultGenesis)
}
