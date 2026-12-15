// Hand-written (not generated).

package finatic

import (
	"context"
	"fmt"
	"iter"
	"net/http"
)

// page is one list response: rows plus the envelope meta.
type page[T any] struct {
	rows []T
	meta map[string]interface{}
}

// tokenPages yields every row, following meta.next_page_token while
// meta.has_more is true. A repeated token stops (it would loop forever).
func tokenPages[T any](fetch func(token string) (page[T], error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		token := ""
		for {
			p, err := fetch(token)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, row := range p.rows {
				if !yield(row, nil) {
					return
				}
			}
			next, _ := p.meta["next_page_token"].(string)
			hasMore, _ := p.meta["has_more"].(bool)
			if !hasMore || next == "" || next == token {
				return
			}
			token = next
		}
	}
}

// offsetPages yields every row, following meta.next_offset while
// meta.has_more is true. A non-advancing offset stops.
func offsetPages[T any](fetch func(offset int32) (page[T], error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var offset int32
		for {
			p, err := fetch(offset)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, row := range p.rows {
				if !yield(row, nil) {
					return
				}
			}
			hasMore, _ := p.meta["has_more"].(bool)
			next, ok := p.meta["next_offset"].(float64)
			if !hasMore || !ok || int32(next) <= offset {
				return
			}
			offset = int32(next)
		}
	}
}

func listError(what string, envelope map[string]interface{}, traceID string, httpResp *http.Response, err error) error {
	if err != nil {
		return fmt.Errorf("finatic: list %s: %w", what, asAPIError(err, httpResp))
	}
	if envelope != nil {
		return fmt.Errorf("finatic: list %s: %w", what, envelopeError(envelope, traceID, httpResp))
	}
	return nil
}

// IterateOrders yields every order of an account (keyset pagination).
// limit <= 0 uses the API default page size.
//
//	for order, err := range client.IterateOrders(ctx, "acct_123", 0) {
//		if err != nil { return err }
//		fmt.Println(order.GetOrderId())
//	}
func (c *Client) IterateOrders(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXBrokerOrder, error] {
	return tokenPages(func(token string) (page[FDXBrokerOrder], error) {
		req := c.API.AccountsAPI.ListOrders(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if token != "" {
			req = req.PageToken(token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return page[FDXBrokerOrder]{}, listError("orders", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return page[FDXBrokerOrder]{s.Data, s.Meta}, nil
	})
}

// IteratePositions yields every position of an account.
func (c *Client) IteratePositions(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXBrokerPosition, error] {
	return tokenPages(func(token string) (page[FDXBrokerPosition], error) {
		req := c.API.AccountsAPI.ListPositions(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if token != "" {
			req = req.PageToken(token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return page[FDXBrokerPosition]{}, listError("positions", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return page[FDXBrokerPosition]{s.Data, s.Meta}, nil
	})
}

// IterateBalances yields every balance row of an account.
func (c *Client) IterateBalances(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXV1Balance, error] {
	return tokenPages(func(token string) (page[FDXV1Balance], error) {
		req := c.API.AccountsAPI.ListBalances(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if token != "" {
			req = req.PageToken(token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return page[FDXV1Balance]{}, listError("balances", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return page[FDXV1Balance]{s.Data, s.Meta}, nil
	})
}

// IterateTransactions yields every transaction row of an account.
func (c *Client) IterateTransactions(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXV1Transaction, error] {
	return tokenPages(func(token string) (page[FDXV1Transaction], error) {
		req := c.API.AccountsAPI.ListTransactions(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if token != "" {
			req = req.PageToken(token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return page[FDXV1Transaction]{}, listError("transactions", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return page[FDXV1Transaction]{s.Data, s.Meta}, nil
	})
}

// IterateAccountResource yields every row of an account resource
// (GET /api/v1/accounts/{accountId}/{resource}).
func (c *Client) IterateAccountResource(ctx context.Context, accountID, resource string, limit int32) iter.Seq2[map[string]interface{}, error] {
	return tokenPages(func(token string) (page[map[string]interface{}], error) {
		req := c.API.AccountsAPI.GetAccountResource(c.Context(ctx), accountID, resource)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if token != "" {
			req = req.PageToken(token)
		}
		return objectPage(resource, req.Execute)
	})
}

// IterateOrderFills yields every fill of an order (offset pagination,
// limit <= 1000).
func (c *Client) IterateOrderFills(ctx context.Context, accountID, orderID string, limit int32) iter.Seq2[FDXBrokerOrderFill, error] {
	return offsetPages(func(offset int32) (page[FDXBrokerOrderFill], error) {
		req := c.API.AccountsAPI.ListOrderFills(c.Context(ctx), accountID, orderID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if offset > 0 {
			req = req.Offset(offset)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return page[FDXBrokerOrderFill]{}, listError("fills", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return page[FDXBrokerOrderFill]{s.Data, s.Meta}, nil
	})
}

func objectPage(what string, execute func() (*ObjectListEnvelope, *http.Response, error)) (page[map[string]interface{}], error) {
	resp, httpResp, err := execute()
	if err != nil || resp.Error != nil {
		return page[map[string]interface{}]{}, listError(what, resp.GetError(), resp.GetTraceId(), httpResp, err)
	}
	s := resp.GetSuccess()
	return page[map[string]interface{}]{s.Data, s.Meta}, nil
}
