// Hand-written (not generated).

package finatic

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Order is a broker order body. Standard fields (symbol, assetType, orderType,
// action, orderQty, timeInForce, limitPrice, ...; camelCase) and provider-specific fields
// are sent as given; Finatic validates them against the account's order
// schema (API.AccountsAPI.GetOrderSchemas).
type Order map[string]interface{}

func orderPayload(order Order) AccountOrderPayload {
	payload := AccountOrderPayload{AdditionalProperties: map[string]interface{}{}}
	for k, v := range order {
		payload.AdditionalProperties[k] = v
	}
	return payload
}

// PlaceOrder submits an order. idempotencyKey is required: it makes the call
// safe to retry and is how Finatic deduplicates commands.
//
//	result, err := client.PlaceOrder(ctx, accountID,
//		finatic.Order{"symbol": "AAPL", "assetType": "equity", "orderType": "market", "action": "buy", "orderQty": 1, "timeInForce": "day"},
//		"partner-order-123")
func (c *Client) PlaceOrder(ctx context.Context, accountID string, order Order, idempotencyKey string) (*FDXBrokerOrderCommandResult, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, errors.New("finatic: PlaceOrder needs an idempotency key")
	}
	body := NewAccountOrderCommandRequest(orderPayload(order))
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
// handled server-side as cancel + replace). idempotencyKey is required.
func (c *Client) ModifyOrder(ctx context.Context, accountID, orderID string, order Order, idempotencyKey string) (*FDXBrokerOrderCommandResult, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, errors.New("finatic: ModifyOrder needs an idempotency key")
	}
	body := NewAccountOrderCommandRequest(orderPayload(order))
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
