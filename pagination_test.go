package finatic

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func order(id string) map[string]string {
	return map[string]string{"orderId": id, "accountId": "acct_1", "status": "filled"}
}

func fill(id string) map[string]string {
	return map[string]string{"fillId": id, "orderId": "ord_1", "securityId": "AAPL", "securityIdType": "ticker",
		"assetType": "equity", "side": "buy", "quantity": "1", "price": "10", "executedAt": "2026-12-12T15:00:00Z"}
}

func TestIterateOrdersFollowsPageToken(t *testing.T) {
	var tokens []string
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"GET /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
			token := r.URL.Query().Get("pageToken")
			tokens = append(tokens, token)
			switch token {
			case "":
				return 200, envelope([]map[string]string{order("o1"), order("o2")}, map[string]interface{}{"limit": 2, "has_more": true, "next_page_token": "p2"})
			case "p2":
				return 200, envelope([]map[string]string{order("o3")}, map[string]interface{}{"limit": 2, "has_more": false})
			}
			return 500, `{}`
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	c.SetSession("sess_1")
	var ids []string
	for order, err := range c.IterateOrders(context.Background(), "acct_1", 2) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, order.OrderId)
	}
	if strings.Join(ids, ",") != "o1,o2,o3" || strings.Join(tokens, ",") != ",p2" {
		t.Fatalf("ids %v tokens %v", ids, tokens)
	}
}

func TestIterateStopsOnRepeatedToken(t *testing.T) {
	calls := 0
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"GET /api/v1/accounts/acct_1/transactions": func(r *http.Request) (int, string) {
			calls++
			return 200, envelope([]map[string]interface{}{{"id": "t", "accountId": "acct_1", "transactionType": "BUY", "transactionDate": "2026-12-01T00:00:00Z", "transactionAmount": 1.5, "unitCode": "USD", "status": "POSTED"}}, map[string]interface{}{"limit": 2, "has_more": true, "next_page_token": "same"})
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	n := 0
	var gotErr error
	for _, err := range c.IterateTransactions(context.Background(), "acct_1", 0) {
		if err != nil {
			gotErr = err
			continue
		}
		n++
	}
	if calls != 2 || n != 2 || !errors.Is(gotErr, ErrPaginationCursor) {
		t.Fatalf("calls %d rows %d err %v", calls, n, gotErr)
	}
}

func TestIterateOrderFillsFollowsOffset(t *testing.T) {
	var offsets []string
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"GET /api/v1/accounts/acct_1/orders/ord_1/fills": func(r *http.Request) (int, string) {
			offset := r.URL.Query().Get("offset")
			offsets = append(offsets, offset)
			if offset == "" || offset == "0" {
				return 200, envelope([]map[string]string{fill("f1"), fill("f2")}, map[string]interface{}{"limit": 2, "has_more": true, "next_offset": 2})
			}
			return 200, envelope([]map[string]string{fill("f3")}, map[string]interface{}{"limit": 2, "has_more": false})
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	n := 0
	for _, err := range c.IterateOrderFills(context.Background(), "acct_1", "ord_1", 2) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != 3 || strings.Join(offsets, ",") != "0,2" {
		t.Fatalf("rows %d offsets %v", n, offsets)
	}
}

func TestIterateSurfacesAPIErrorAndEarlyBreak(t *testing.T) {
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"GET /api/v1/accounts/acct_1/positions": func(r *http.Request) (int, string) {
			return 403, `{"error":{"message":"no grant","code":"forbidden"},"trace_id":"t"}`
		},
		"GET /api/v1/accounts/acct_1/balances": func(r *http.Request) (int, string) {
			return 200, envelope([]map[string]string{{"balanceId": "b1", "accountId": "acct_1", "balanceType": "CASH"}, {"balanceId": "b2", "accountId": "acct_1", "balanceType": "CASH"}}, map[string]interface{}{"limit": 2, "has_more": true, "next_page_token": "n"})
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	for _, err := range c.IteratePositions(context.Background(), "acct_1", 0) {
		if err == nil || !strings.Contains(err.Error(), "forbidden") {
			t.Fatalf("err = %v", err)
		}
	}
	n := 0
	for range c.IterateBalances(context.Background(), "acct_1", 0) {
		n++
		break
	}
	if n != 1 {
		t.Fatal("break not honored")
	}
}

func TestPaginateGenericTokenAndOffset(t *testing.T) {
	var cursors []Cursor
	rows := Paginate(func(c Cursor) (Page[int], error) {
		cursors = append(cursors, c)
		switch c.Token {
		case "":
			return Page[int]{Rows: []int{1, 2}, Meta: map[string]interface{}{"has_more": true, "next_page_token": "a"}}, nil
		case "a":
			return Page[int]{Rows: []int{3}, Meta: map[string]interface{}{"has_more": false}}, nil
		}
		return Page[int]{}, nil
	})
	var got []int
	for r, err := range rows {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 3 || len(cursors) != 2 || cursors[1].Token != "a" {
		t.Fatalf("got %v cursors %v", got, cursors)
	}

	cursors = nil
	got = nil
	for r, err := range Paginate(func(c Cursor) (Page[int], error) {
		cursors = append(cursors, c)
		if c.Offset == 0 {
			return Page[int]{Rows: []int{1, 2}, Meta: map[string]interface{}{"has_more": true, "next_offset": float64(2)}}, nil
		}
		// Offset that does not advance is an error, not a silent stop.
		return Page[int]{Rows: []int{3}, Meta: map[string]interface{}{"has_more": true, "next_offset": float64(2)}}, nil
	}) {
		if err != nil {
			if !errors.Is(err, ErrPaginationCursor) {
				t.Fatal(err)
			}
			continue
		}
		got = append(got, r)
	}
	if len(got) != 3 || len(cursors) != 2 || cursors[1].Offset != 2 {
		t.Fatalf("got %v cursors %v", got, cursors)
	}
}

func TestPaginateStopsOnRepeatedTokenAndSurfacesError(t *testing.T) {
	calls := 0
	var cursorErr error
	for _, err := range Paginate(func(c Cursor) (Page[int], error) {
		calls++
		return Page[int]{Rows: []int{1}, Meta: map[string]interface{}{"has_more": true, "next_page_token": "same"}}, nil
	}) {
		if err != nil {
			cursorErr = err
		}
	}
	if calls != 2 || !errors.Is(cursorErr, ErrPaginationCursor) {
		t.Fatalf("calls = %d err %v, want 2 and ErrPaginationCursor", calls, cursorErr)
	}

	// A-B-A loop: a token seen two pages ago is caught too.
	tokens := []string{"A", "B", "A"}
	calls = 0
	cursorErr = nil
	for _, err := range Paginate(func(c Cursor) (Page[int], error) {
		next := tokens[calls]
		calls++
		return Page[int]{Rows: []int{1}, Meta: map[string]interface{}{"has_more": true, "next_page_token": next}}, nil
	}) {
		if err != nil {
			cursorErr = err
		}
	}
	if calls != 3 || !errors.Is(cursorErr, ErrPaginationCursor) {
		t.Fatalf("A-B-A: calls = %d err %v", calls, cursorErr)
	}

	// has_more with no cursor at all.
	cursorErr = nil
	for _, err := range Paginate(func(c Cursor) (Page[int], error) {
		return Page[int]{Rows: []int{1}, Meta: map[string]interface{}{"has_more": true}}, nil
	}) {
		if err != nil {
			cursorErr = err
		}
	}
	if !errors.Is(cursorErr, ErrPaginationCursor) {
		t.Fatalf("missing cursor: err %v", cursorErr)
	}

	boom := &APIError{StatusCode: 500, Message: "boom"}
	n := 0
	var seen error
	for _, err := range Paginate(func(c Cursor) (Page[int], error) {
		n++
		if n == 2 {
			return Page[int]{}, boom
		}
		return Page[int]{Rows: []int{1}, Meta: map[string]interface{}{"has_more": true, "next_page_token": "t"}}, nil
	}) {
		if err != nil {
			seen = err
		}
	}
	if seen != boom || n != 2 {
		t.Fatalf("err %v n %d", seen, n)
	}
}
