// Hand-written (not generated).

package finatic

import (
	"context"
	"fmt"
	"iter"
	"net/http"
)

// Page is one list response: the rows and the envelope meta
// (success.meta: has_more, next_page_token, next_offset).
type Page[T any] struct {
	Rows []T
	Meta map[string]interface{}
}

// Cursor is where to resume. Token is set after a page that returned
// meta.next_page_token (send it as page_token); Offset after one that
// returned meta.next_offset (send it as offset). Both are zero on the first
// call.
type Cursor struct {
	Token  string
	Offset int32
}

// Paginate yields every row of any generated list call, lazily, one page at a
// time. fetch gets the cursor for the next page and returns its rows and meta;
// it follows meta.next_page_token (token mode) or meta.next_offset (offset
// mode) while meta.has_more is true. It stops on a repeated token, an offset
// that does not advance, or an error (yielded once as the second value).
//
//	rows := finatic.Paginate(func(c finatic.Cursor) (finatic.Page[finatic.FDXBrokerOrder], error) {
//		req := client.API.AccountsAPI.ListOrders(client.Context(ctx), accountID)
//		if c.Token != "" {
//			req = req.PageToken(c.Token)
//		}
//		resp, httpResp, err := req.Execute()
//		if err != nil {
//			return finatic.Page[finatic.FDXBrokerOrder]{}, finatic.AsAPIError(err, httpResp)
//		}
//		s := resp.GetSuccess()
//		return finatic.Page[finatic.FDXBrokerOrder]{Rows: s.Data, Meta: s.Meta}, nil
//	})
func Paginate[T any](fetch func(cursor Cursor) (Page[T], error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var cur Cursor
		for {
			p, err := fetch(cur)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, row := range p.Rows {
				if !yield(row, nil) {
					return
				}
			}
			if hasMore, _ := p.Meta["has_more"].(bool); !hasMore {
				return
			}
			if next, _ := p.Meta["next_page_token"].(string); next != "" {
				if next == cur.Token {
					return
				}
				cur = Cursor{Token: next}
				continue
			}
			next, ok := p.Meta["next_offset"].(float64)
			if !ok || int32(next) <= cur.Offset {
				return
			}
			cur = Cursor{Offset: int32(next)}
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
	return Paginate(func(cur Cursor) (Page[FDXBrokerOrder], error) {
		req := c.API.AccountsAPI.ListOrders(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if cur.Token != "" {
			req = req.PageToken(cur.Token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return Page[FDXBrokerOrder]{}, listError("orders", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return Page[FDXBrokerOrder]{Rows: s.Data, Meta: s.Meta}, nil
	})
}

// IteratePositions yields every position of an account.
func (c *Client) IteratePositions(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXBrokerPosition, error] {
	return Paginate(func(cur Cursor) (Page[FDXBrokerPosition], error) {
		req := c.API.AccountsAPI.ListPositions(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if cur.Token != "" {
			req = req.PageToken(cur.Token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return Page[FDXBrokerPosition]{}, listError("positions", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return Page[FDXBrokerPosition]{Rows: s.Data, Meta: s.Meta}, nil
	})
}

// IterateBalances yields every balance row of an account.
func (c *Client) IterateBalances(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXV1Balance, error] {
	return Paginate(func(cur Cursor) (Page[FDXV1Balance], error) {
		req := c.API.AccountsAPI.ListBalances(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if cur.Token != "" {
			req = req.PageToken(cur.Token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return Page[FDXV1Balance]{}, listError("balances", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return Page[FDXV1Balance]{Rows: s.Data, Meta: s.Meta}, nil
	})
}

// IterateTransactions yields every transaction row of an account.
func (c *Client) IterateTransactions(ctx context.Context, accountID string, limit int32) iter.Seq2[FDXV1Transaction, error] {
	return Paginate(func(cur Cursor) (Page[FDXV1Transaction], error) {
		req := c.API.AccountsAPI.ListTransactions(c.Context(ctx), accountID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if cur.Token != "" {
			req = req.PageToken(cur.Token)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return Page[FDXV1Transaction]{}, listError("transactions", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return Page[FDXV1Transaction]{Rows: s.Data, Meta: s.Meta}, nil
	})
}

// IterateAccountResource yields every row of an account resource
// (GET /api/v1/accounts/{accountId}/{resource}).
func (c *Client) IterateAccountResource(ctx context.Context, accountID, resource string, limit int32) iter.Seq2[map[string]interface{}, error] {
	return Paginate(func(cur Cursor) (Page[map[string]interface{}], error) {
		req := c.API.AccountsAPI.GetAccountResource(c.Context(ctx), accountID, resource)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if cur.Token != "" {
			req = req.PageToken(cur.Token)
		}
		return objectPage(resource, req.Execute)
	})
}

// IterateOrderFills yields every fill of an order (offset pagination,
// limit <= 1000).
func (c *Client) IterateOrderFills(ctx context.Context, accountID, orderID string, limit int32) iter.Seq2[FDXBrokerOrderFill, error] {
	return Paginate(func(cur Cursor) (Page[FDXBrokerOrderFill], error) {
		req := c.API.AccountsAPI.ListOrderFills(c.Context(ctx), accountID, orderID)
		if limit > 0 {
			req = req.Limit(limit)
		}
		if cur.Offset > 0 {
			req = req.Offset(cur.Offset)
		}
		resp, httpResp, err := req.Execute()
		if err != nil || resp.Error != nil {
			return Page[FDXBrokerOrderFill]{}, listError("fills", resp.GetError(), resp.GetTraceId(), httpResp, err)
		}
		s := resp.GetSuccess()
		return Page[FDXBrokerOrderFill]{Rows: s.Data, Meta: s.Meta}, nil
	})
}

func objectPage(what string, execute func() (*ObjectListEnvelope, *http.Response, error)) (Page[map[string]interface{}], error) {
	resp, httpResp, err := execute()
	if err != nil || resp.Error != nil {
		return Page[map[string]interface{}]{}, listError(what, resp.GetError(), resp.GetTraceId(), httpResp, err)
	}
	s := resp.GetSuccess()
	return Page[map[string]interface{}]{Rows: s.Data, Meta: s.Meta}, nil
}
