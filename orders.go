// Hand-written (not generated).

package finatic

import (
	"context"
	"errors"
	"fmt"
	"github.com/FinaticORG/FinaticServerSDK-Go/openapi"
	"strings"
)

// Order is a broker order body. Standard fields use the wire names (camelCase):
// symbol, assetType, orderType, action, orderQty, price, stopPrice,
// timeInForce. Send prices and quantities as a Decimal or a decimal string ("10.50"). A native
// float32/float64 is accepted for compatibility and converted by its shortest round-trip
// digits (0.1 is sent as 0.1); NaN and Inf are rejected. Provider-specific fields are sent as given; Finatic validates
// the body against the account's order schema (API.AccountsAPI.GetOrderSchemas).
type Order map[string]interface{}

// orderAssetTypes maps the canonical wire values and the uppercase read-model
// names (FDXAssetType) to the value the order API accepts. Same table as the
// Node SDK (toOrderAssetTypeWire).
var orderAssetTypes = map[string]string{
	"EQUITY": "equity", "OPTION": "equity_option", "EQUITY_OPTION": "equity_option",
	"CRYPTO": "crypto", "FUTURE": "future", "FUTURE_OPTION": "future_option",
	"FOREX": "forex", "BOND": "bond", "CFD": "cfd", "EVENT_CONTRACT": "event_contract",
}

func orderPayload(order Order) (AccountOrderPayload, error) {
	payload := AccountOrderPayload{AdditionalProperties: map[string]interface{}{}}
	for k, v := range order {
		v, err := openapi.ExactAmounts(v)
		if err != nil {
			return payload, fmt.Errorf("finatic: order field %q: %w", k, err)
		}
		if k == "assetType" || k == "asset_type" {
			if text, ok := v.(string); ok {
				if wire, known := orderAssetTypes[strings.ToUpper(strings.TrimSpace(text))]; known {
					v = wire
				}
			}
		}
		payload.AdditionalProperties[k] = v
	}
	return payload, nil
}

// OrderOption sets an optional field of an order command.
type OrderOption func(*AccountOrderCommandRequest)

// WithOrderBroker sends the broker hint (the broker id, for example
// "alpaca") with PlaceOrder or ModifyOrder.
func WithOrderBroker(broker string) OrderOption {
	return func(r *AccountOrderCommandRequest) { r.SetBroker(broker) }
}

func orderCommand(order Order, opts []OrderOption) (*AccountOrderCommandRequest, error) {
	payload, err := orderPayload(order)
	if err != nil {
		return nil, err
	}
	req := NewAccountOrderCommandRequest(payload)
	for _, opt := range opts {
		opt(req)
	}
	return req, nil
}

// PlaceOrder submits an order. idempotencyKey is required: it makes the call
// safe to retry and is how Finatic deduplicates commands. A known assetType
// (including the uppercase read-model names such as "EQUITY" or "OPTION") is
// sent as the lowercase wire value.
//
//	result, err := client.PlaceOrder(ctx, accountID,
//		finatic.Order{"symbol": "AAPL", "assetType": "equity", "orderType": "limit", "action": "buy", "orderQty": "1", "price": "190.50", "timeInForce": "day"},
//		"partner-order-123")
func (c *Client) PlaceOrder(ctx context.Context, accountID string, order Order, idempotencyKey string, opts ...OrderOption) (*FDXBrokerOrderCommandResult, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, errors.New("finatic: PlaceOrder needs an idempotency key")
	}
	body, err := orderCommand(order, opts)
	if err != nil {
		return nil, err
	}
	resp, httpResp, err := c.API.AccountsAPI.PlaceOrder(c.Context(ctx), accountID).
		IdempotencyKey(idempotencyKey).AccountOrderCommandRequest(*body).Execute()
	if err != nil {
		return nil, fmt.Errorf("finatic: place order: %w", asAPIError(err, httpResp))
	}
	if resp.Error != nil {
		return nil, envelopeError(resp.Error, resp.GetTraceId(), httpResp)
	}
	s := resp.GetSuccess()
	data := s.GetData()
	return &data, nil
}

// ModifyOrder changes an open order (brokers without native modify are
// handled server-side as cancel + replace). Send only the fields that change,
// with their wire names (orderQty, price, stopPrice, timeInForce).
// idempotencyKey is required.
//
//	_, err := client.ModifyOrder(ctx, accountID, orderID, finatic.Order{"price": "10.50", "orderQty": "2"}, "partner-modify-1")
func (c *Client) ModifyOrder(ctx context.Context, accountID, orderID string, order Order, idempotencyKey string, opts ...OrderOption) (*FDXBrokerOrderCommandResult, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, errors.New("finatic: ModifyOrder needs an idempotency key")
	}
	body, err := orderCommand(order, opts)
	if err != nil {
		return nil, err
	}
	resp, httpResp, err := c.API.AccountsAPI.ModifyOrder(c.Context(ctx), accountID, orderID).
		IdempotencyKey(idempotencyKey).AccountOrderCommandRequest(*body).Execute()
	if err != nil {
		return nil, fmt.Errorf("finatic: modify order: %w", asAPIError(err, httpResp))
	}
	if resp.Error != nil {
		return nil, envelopeError(resp.Error, resp.GetTraceId(), httpResp)
	}
	s := resp.GetSuccess()
	data := s.GetData()
	return &data, nil
}

// CancelOrder cancels an order. idempotencyKey is required.
func (c *Client) CancelOrder(ctx context.Context, accountID, orderID, idempotencyKey string) (*FDXBrokerOrderCommandResult, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, errors.New("finatic: CancelOrder needs an idempotency key")
	}
	resp, httpResp, err := c.API.AccountsAPI.CancelOrder(c.Context(ctx), accountID, orderID).
		IdempotencyKey(idempotencyKey).Execute()
	if err != nil {
		return nil, fmt.Errorf("finatic: cancel order: %w", asAPIError(err, httpResp))
	}
	if resp.Error != nil {
		return nil, envelopeError(resp.Error, resp.GetTraceId(), httpResp)
	}
	s := resp.GetSuccess()
	data := s.GetData()
	return &data, nil
}
