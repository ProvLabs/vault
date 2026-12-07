package types_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/provlabs/vault/types"
)

func TestDefaultParams(t *testing.T) {
	params := types.DefaultParams()

	assert.Equal(t, types.DefaultTechFeeAddress.String(), params.TechFeeAddress, "default tech fee address")
	assert.Equal(t, uint32(types.DefaultAumFeeBips), params.DefaultAumFeeBips, "default AUM fee bips")
	assert.Equal(t, uint32(types.DefaultMaxAumFeeBips), params.MaxAumFeeBips, "default max AUM fee bips")
	assert.False(t, params.GovOnlyVaultCreation, "vault creation should be open to any signer by default so a chain must opt in to the governance gate")
	require.NoError(t, params.Validate(), "default params should be valid")
}

func TestGetDefaultGovOnlyVaultCreation(t *testing.T) {
	tests := []struct {
		name     string
		chainID  string
		expected bool
	}{
		{
			name:     "mainnet gates vault creation on governance",
			chainID:  types.MainnetChainID,
			expected: true,
		},
		{
			name:     "testnet leaves vault creation open",
			chainID:  types.TestnetChainID,
			expected: false,
		},
		{
			name:     "local chain leaves vault creation open",
			chainID:  "vaulty-1",
			expected: false,
		},
		{
			name:     "empty chain id leaves vault creation open",
			chainID:  "",
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, types.GetDefaultGovOnlyVaultCreation(tc.chainID), "default gov-only vault creation for chain %q", tc.chainID)
		})
	}
}

func TestParams_Validate_GovOnlyVaultCreation(t *testing.T) {
	tests := []struct {
		name    string
		govOnly bool
	}{
		{
			name:    "gate enabled is valid",
			govOnly: true,
		},
		{
			name:    "gate disabled is valid",
			govOnly: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := types.DefaultParams()
			params.GovOnlyVaultCreation = tc.govOnly

			assert.NoError(t, params.Validate(), "either setting of gov_only_vault_creation should validate")
		})
	}
}

func TestParams_Validate_AumFeeBipsBounds(t *testing.T) {
	tests := []struct {
		name              string
		defaultAumFeeBips uint32
		maxAumFeeBips     uint32
		expectedErr       string
	}{
		{
			name:              "default below the cap is valid",
			defaultAumFeeBips: 15,
			maxAumFeeBips:     100,
		},
		{
			name:              "default equal to the cap is valid",
			defaultAumFeeBips: 100,
			maxAumFeeBips:     100,
		},
		{
			name:              "zero cap with zero default disables fees and is valid",
			defaultAumFeeBips: 0,
			maxAumFeeBips:     0,
		},
		{
			name:              "cap at the absolute ceiling is valid",
			defaultAumFeeBips: 15,
			maxAumFeeBips:     types.AbsoluteMaxAumFeeBips,
		},
		{
			name:              "default above the cap is rejected",
			defaultAumFeeBips: 101,
			maxAumFeeBips:     100,
			expectedErr:       "invalid DefaultAumFeeBips: 101 exceeds MaxAumFeeBips 100",
		},
		{
			name:              "unset cap with a nonzero default is rejected",
			defaultAumFeeBips: 15,
			maxAumFeeBips:     0,
			expectedErr:       "invalid DefaultAumFeeBips: 15 exceeds MaxAumFeeBips 0",
		},
		{
			name:              "cap above the absolute ceiling is rejected",
			defaultAumFeeBips: 15,
			maxAumFeeBips:     types.AbsoluteMaxAumFeeBips + 1,
			expectedErr:       "invalid MaxAumFeeBips: 10001 (max 10000)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := types.DefaultParams()
			params.DefaultAumFeeBips = tc.defaultAumFeeBips
			params.MaxAumFeeBips = tc.maxAumFeeBips

			err := params.Validate()
			if tc.expectedErr == "" {
				assert.NoError(t, err, "default %d with cap %d should validate", tc.defaultAumFeeBips, tc.maxAumFeeBips)
				return
			}
			assert.EqualError(t, err, tc.expectedErr, "default %d with cap %d should be rejected", tc.defaultAumFeeBips, tc.maxAumFeeBips)
		})
	}
}
