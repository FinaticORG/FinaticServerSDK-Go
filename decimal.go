// Hand-written (not generated).

package finatic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
)

// Decimal is an exact decimal number kept as its text ("187.25"). Every number in
// the generated models (quantities, prices, commissions, balances...) is a Decimal,
// so money never passes through float64. It reads a JSON number or a decimal string
// and writes a plain JSON number. Use Rat or Float for arithmetic.
type Decimal string

var decimalPattern = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// NewDecimal checks s and returns it as a Decimal.
func NewDecimal(s string) (Decimal, error) {
	if !decimalPattern.MatchString(s) {
		return "", fmt.Errorf("finatic: %q is not a decimal number", s)
	}
	return Decimal(s), nil
}

// String returns the decimal text.
func (d Decimal) String() string { return string(d) }

// Rat returns the exact value.
func (d Decimal) Rat() (*big.Rat, bool) { return new(big.Rat).SetString(string(d)) }

// Float returns the nearest float64 (lossy; for display or approximate math only).
func (d Decimal) Float() (float64, error) {
	var f float64
	_, err := fmt.Sscan(string(d), &f)
	return f, err
}

// MarshalJSON writes the decimal as a JSON number (the empty Decimal as null).
func (d Decimal) MarshalJSON() ([]byte, error) {
	if d == "" {
		return []byte("null"), nil
	}
	if !decimalPattern.MatchString(string(d)) {
		return nil, fmt.Errorf("finatic: %q is not a decimal number", string(d))
	}
	return []byte(d), nil
}

// UnmarshalJSON reads a JSON number or a decimal string, keeping every digit.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	text := string(data)
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
	}
	if !decimalPattern.MatchString(text) {
		return fmt.Errorf("finatic: %s is not a decimal number", string(data))
	}
	*d = Decimal(text)
	return nil
}

// NullableDecimal is the optional, nullable form used by the generated models.
type NullableDecimal struct {
	value *Decimal
	isSet bool
}

func (v NullableDecimal) Get() *Decimal { return v.value }

func (v *NullableDecimal) Set(val *Decimal) {
	v.value = val
	v.isSet = true
}

func (v NullableDecimal) IsSet() bool { return v.isSet }

func (v *NullableDecimal) Unset() {
	v.value = nil
	v.isSet = false
}

func NewNullableDecimal(val *Decimal) *NullableDecimal {
	return &NullableDecimal{value: val, isSet: true}
}

func (v NullableDecimal) MarshalJSON() ([]byte, error) {
	if v.value == nil {
		return []byte("null"), nil
	}
	return v.value.MarshalJSON()
}

func (v *NullableDecimal) UnmarshalJSON(src []byte) error {
	v.isSet = true
	if bytes.Equal(bytes.TrimSpace(src), []byte("null")) {
		v.value = nil
		return nil
	}
	var d Decimal
	if err := d.UnmarshalJSON(src); err != nil {
		return err
	}
	v.value = &d
	return nil
}
