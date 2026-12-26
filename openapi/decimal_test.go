package openapi

import (
	"encoding/json"
	"testing"
)

// Orders, fills and positions keep their money digits whether the API sends a decimal as a
// JSON string or a JSON number (COV15-04: numbers were float64).
func TestModelsKeepMoneyDigits(t *testing.T) {
	var p FDXBrokerPosition
	if err := json.Unmarshal([]byte(`{"accountId":"acct_1","connectionId":"conn_1","securityId":"AAPL","securityIdType":"ticker",
		"assetType":"EQUITY","quantity":10,"averageBuyPrice":"187.25","currentPrice":190.1,"marketValue":"1901",
		"unrealizedProfitLoss":-0.000000000000000001,"status":"OPEN"}`), &p); err != nil {
		t.Fatal(err)
	}
	if got := p.Quantity; got != "10" {
		t.Fatalf("quantity %v", got)
	}
	if got := p.AverageBuyPrice.Get(); got == nil || *got != "187.25" {
		t.Fatalf("averageBuyPrice %v", got)
	}
	if got := p.CurrentPrice.Get(); got == nil || *got != "190.1" {
		t.Fatalf("currentPrice %v", got)
	}
	if got := p.UnrealizedProfitLoss.Get(); got == nil || *got != "-0.000000000000000001" {
		t.Fatalf("unrealizedProfitLoss %v", got)
	}

	var o FDXBrokerOrder
	if err := json.Unmarshal([]byte(`{"orderId":"ord_1","accountId":"acct_1","status":"filled","commission":0.35,
		"legs":[{"legIndex":0,"securityId":"AAPL","securityIdType":"ticker","assetType":"equity","side":"buy",
		"quantity":"12345678901234567890.123456789","limitPrice":187.25}]}`), &o); err != nil {
		t.Fatal(err)
	}
	if got := o.Commission.Get(); got == nil || *got != "0.35" {
		t.Fatalf("commission %v", got)
	}
	leg := o.Legs[0]
	if q := leg.Quantity.Get(); q == nil || *q != "12345678901234567890.123456789" || *leg.LimitPrice.Get() != "187.25" {
		t.Fatalf("leg %+v", leg)
	}
	out, err := json.Marshal(leg)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]json.RawMessage
	_ = json.Unmarshal(out, &back)
	if string(back["quantity"]) != "12345678901234567890.123456789" || string(back["limitPrice"]) != "187.25" {
		t.Fatalf("leg encodes as %s", out)
	}

	var f FDXBrokerOrderFill
	if err := json.Unmarshal([]byte(`{"fillId":"fill_1","orderId":"ord_1","securityId":"AAPL","securityIdType":"ticker",
		"assetType":"equity","side":"buy","quantity":"1.5","price":187.25,"commission":"0.01",
		"executedAt":"2026-12-12T15:00:00Z"}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.Quantity != "1.5" || f.Price != "187.25" || *f.Commission.Get() != "0.01" {
		t.Fatalf("fill %+v", f)
	}
}

func TestDecimalRejectsNonNumbers(t *testing.T) {
	var d Decimal
	for _, bad := range []string{`"abc"`, `true`, `"1,234.5"`, `{}`} {
		if err := json.Unmarshal([]byte(bad), &d); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	if _, err := NewDecimal("1e-18"); err != nil {
		t.Fatal(err)
	}
	r, ok := Decimal("0.1").Rat()
	if !ok || r.String() != "1/10" {
		t.Fatalf("rat %v", r)
	}
}

// A leg size the broker did not report is null, not zero.
func TestNullLegQuantityDecodes(t *testing.T) {
	var leg FDXOrderLeg
	if err := json.Unmarshal([]byte(`{"legIndex":0,"securityId":"AAPL","securityIdType":"ticker","assetType":"equity","side":"buy","quantity":null}`), &leg); err != nil {
		t.Fatal(err)
	}
	if !leg.Quantity.IsSet() || leg.Quantity.Get() != nil {
		t.Fatalf("quantity %v", leg.Quantity.Get())
	}
}
