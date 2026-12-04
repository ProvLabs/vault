package types

import (
	fmt "fmt"
	"math/big"
	"strings"

	sdkmath "cosmossdk.io/math"
)

const (
	// MaxIntStringLength bounds a caller-supplied integer string, since a math.Int caps at
	// MaxBitLen = 256 and so is never more than 78 decimal digits.
	MaxIntStringLength = 80

	// MaxDecStringLength bounds a caller-supplied decimal string, which adds a decimal point
	// and LegacyPrecision fractional digits to the integer bound.
	MaxDecStringLength = MaxIntStringLength + 1 + sdkmath.LegacyPrecision
)

// ValidateIntStringLength rejects an over-length integer string before math/big scans it, naming
// the field rather than echoing the value so an unbounded input is never reflected back.
func ValidateIntStringLength(field, value string) error {
	if len(value) > MaxIntStringLength {
		return fmt.Errorf("invalid %s: must be at most %d characters", field, MaxIntStringLength)
	}
	return nil
}

// ValidateDecStringLength rejects an over-length decimal string before math/big scans it, naming
// the field rather than echoing the value so an unbounded input is never reflected back.
func ValidateDecStringLength(field, value string) error {
	if len(value) > MaxDecStringLength {
		return fmt.Errorf("invalid %s: must be at most %d characters", field, MaxDecStringLength)
	}
	return nil
}

// ParseIntString parses a caller-supplied integer string as base-10, accepting only an optional
// leading minus sign followed by decimal digits. math.Int's own parser auto-detects the base, so a
// hexadecimal, binary, underscore-separated, or leading-zero octal literal would otherwise be
// silently read as a different quantity. Errors name the field rather than echoing the value.
func ParseIntString(field, value string) (sdkmath.Int, error) {
	if err := ValidateIntStringLength(field, value); err != nil {
		return sdkmath.Int{}, err
	}
	invalidErr := fmt.Errorf("invalid %s: must be a valid integer", field)
	if !isDecimalIntegerLiteral(value) {
		return sdkmath.Int{}, invalidErr
	}
	parsed, ok := new(big.Int).SetString(value, 10)
	if !ok || parsed.BitLen() > sdkmath.MaxBitLen {
		return sdkmath.Int{}, invalidErr
	}
	return sdkmath.NewIntFromBigInt(parsed), nil
}

// CanonicalIntString returns value in canonical base-10 form, leaving an empty value empty.
func CanonicalIntString(field, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	parsed, err := ParseIntString(field, value)
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

// isDecimalIntegerLiteral reports whether value is an optional minus sign followed by one or more
// ASCII decimal digits, with no base prefix, separator, sign variant, or surrounding whitespace.
func isDecimalIntegerLiteral(value string) bool {
	digits := strings.TrimPrefix(value, "-")
	if digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
