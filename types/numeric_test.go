package types_test

import (
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	"github.com/provlabs/vault/types"
)

func TestValidateIntStringLength(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		expErr    string
		expEchoed bool
	}{
		{
			name:  "empty string is within the bound",
			value: "",
		},
		{
			name:  "ordinary amount is within the bound",
			value: "100000000000",
		},
		{
			name:  "largest representable math.Int is within the bound",
			value: maxRepresentableIntString(t),
		},
		{
			name:  "string exactly at the bound is accepted",
			value: strings.Repeat("9", types.MaxIntStringLength),
		},
		{
			name:   "string one character over the bound is rejected",
			value:  strings.Repeat("9", types.MaxIntStringLength+1),
			expErr: "invalid shares amount: must be at most 80 characters",
		},
		{
			name:      "oversized value is not echoed into the error",
			value:     strings.Repeat("7", 4096),
			expErr:    "invalid shares amount: must be at most 80 characters",
			expEchoed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := types.ValidateIntStringLength("shares amount", tc.value)
			if tc.expErr == "" {
				require.NoError(t, err, "ValidateIntStringLength should accept a %d character value", len(tc.value))
				return
			}
			require.EqualError(t, err, tc.expErr, "ValidateIntStringLength error for a %d character value", len(tc.value))
			if tc.expEchoed {
				assert.NotContains(t, err.Error(), tc.value, "ValidateIntStringLength must not echo the caller-supplied value")
			}
		})
	}
}

func TestValidateDecStringLength(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		expErr string
	}{
		{
			name:  "empty string is within the bound",
			value: "",
		},
		{
			name:  "ordinary rate is within the bound",
			value: "0.055",
		},
		{
			name:  "fully precise rate at maximum magnitude is within the bound",
			value: maxRepresentableIntString(t) + "." + strings.Repeat("9", sdkmath.LegacyPrecision),
		},
		{
			name:  "string exactly at the bound is accepted",
			value: strings.Repeat("9", types.MaxDecStringLength),
		},
		{
			name:   "string one character over the bound is rejected",
			value:  strings.Repeat("9", types.MaxDecStringLength+1),
			expErr: "invalid interest rate: must be at most 99 characters",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := types.ValidateDecStringLength("interest rate", tc.value)
			if tc.expErr == "" {
				require.NoError(t, err, "ValidateDecStringLength should accept a %d character value", len(tc.value))
				return
			}
			require.EqualError(t, err, tc.expErr, "ValidateDecStringLength error for a %d character value", len(tc.value))
		})
	}
}

// maxRepresentableIntString returns the largest value a math.Int can hold, asserting it fits
// inside MaxIntStringLength so the bound can never reject a valid amount.
func maxRepresentableIntString(t *testing.T) string {
	t.Helper()
	maxBig := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), sdkmath.MaxBitLen), big.NewInt(1))
	maxInt, ok := sdkmath.NewIntFromString(maxBig.String())
	require.True(t, ok, "the largest %d-bit value must be a representable math.Int", sdkmath.MaxBitLen)
	s := maxInt.String()
	require.LessOrEqual(t, len(s), types.MaxIntStringLength, "MaxIntStringLength must admit the largest representable math.Int %s", s)
	return s
}

func TestParseIntString(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		expInt    string
		expErr    string
		expEchoed bool
	}{
		{
			name:   "plain decimal amount is parsed",
			value:  "100000000000",
			expInt: "100000000000",
		},
		{
			name:   "zero is parsed",
			value:  "0",
			expInt: "0",
		},
		{
			name:   "leading zeros are read as decimal, not octal",
			value:  "0017",
			expInt: "17",
		},
		{
			name:   "negative decimal amount is parsed so the caller can apply its own sign policy",
			value:  "-100",
			expInt: "-100",
		},
		{
			name:   "largest representable math.Int is parsed",
			value:  maxRepresentableIntString(t),
			expInt: maxRepresentableIntString(t),
		},
		{
			name:   "empty string is rejected",
			value:  "",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "lone minus sign is rejected",
			value:  "-",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "double minus sign is rejected",
			value:  "--5",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "explicit plus sign is rejected",
			value:  "+5",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "hexadecimal literal is rejected instead of being read as 16",
			value:  "0x10",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "octal literal is rejected instead of being read as 8",
			value:  "0o10",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "binary literal is rejected instead of being read as 2",
			value:  "0b10",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "underscore-separated literal is rejected instead of being read as 1000",
			value:  "1_000",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "decimal point is rejected",
			value:  "1.5",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "surrounding whitespace is rejected",
			value:  " 5 ",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "non-ASCII digits are rejected",
			value:  "١٢٣",
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "value beyond the math.Int bit length is rejected",
			value:  "1" + strings.Repeat("0", 78),
			expErr: "invalid shares amount: must be a valid integer",
		},
		{
			name:   "over-length string is rejected by the length bound first",
			value:  strings.Repeat("9", types.MaxIntStringLength+1),
			expErr: "invalid shares amount: must be at most 80 characters",
		},
		{
			name:      "malformed value is not echoed into the error",
			value:     "bogus-<echo-probe>",
			expErr:    "invalid shares amount: must be a valid integer",
			expEchoed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := types.ParseIntString("shares amount", tc.value)
			if tc.expErr == "" {
				require.NoError(t, err, "ParseIntString should accept %q", tc.value)
				assert.Equal(t, tc.expInt, parsed.String(), "ParseIntString result for %q", tc.value)
				return
			}
			require.EqualError(t, err, tc.expErr, "ParseIntString error for %q", tc.value)
			if tc.expEchoed {
				assert.NotContains(t, err.Error(), tc.value, "ParseIntString must not echo the caller-supplied value")
			}
		})
	}
}

func TestCanonicalIntString(t *testing.T) {
	tests := []struct {
		name         string
		value        string
		expCanonical string
		expErr       string
	}{
		{
			name:         "empty value stays empty",
			value:        "",
			expCanonical: "",
		},
		{
			name:         "canonical value is unchanged",
			value:        "100",
			expCanonical: "100",
		},
		{
			name:         "leading zeros are dropped without changing the decimal value",
			value:        "0100",
			expCanonical: "100",
		},
		{
			name:         "leading zero before a non-octal digit keeps its decimal value",
			value:        "09",
			expCanonical: "9",
		},
		{
			name:         "repeated zeros collapse to a single zero",
			value:        "000",
			expCanonical: "0",
		},
		{
			name:   "hexadecimal literal is rejected",
			value:  "0x10",
			expErr: "invalid max swap in value: must be a valid integer",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			canonical, err := types.CanonicalIntString("max swap in value", tc.value)
			if tc.expErr != "" {
				require.EqualError(t, err, tc.expErr, "CanonicalIntString(%q) should reject the value", tc.value)
				return
			}
			require.NoError(t, err, "CanonicalIntString(%q) should accept the value", tc.value)
			assert.Equal(t, tc.expCanonical, canonical, "CanonicalIntString(%q) should return the canonical base-10 form", tc.value)
		})
	}
}
