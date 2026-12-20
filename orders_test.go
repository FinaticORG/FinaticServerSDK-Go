package finatic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestPlaceOrderSendsEveryField(t *testing.T) {
	var body map[string]interface{}
	var key string
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			key = r.Header.Get("Idempotency-Key")
			return 200, envelope(map[string]interface{}{"action": "place", "accepted": true, "order": order("o1")}, nil)
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	c.SetSession("sess_1")
	result, err := c.PlaceOrder(context.Background(), "acct_1", Order{
		"symbol": "AAPL", "assetType": "EQUITY", "orderQty": "1", "action": "buy", "orderType": "limit",
		"price": "190.50", "timeInForce": "day", "providerSpecificFlag": "x",
	}, "partner-order-123", WithOrderBroker("alpaca"))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Accepted || result.Order.OrderId != "o1" {
		t.Fatalf("result = %+v", result)
	}
	order, _ := body["order"].(map[string]interface{})
	for _, field := range []string{"symbol", "orderQty", "action", "orderType", "price", "timeInForce", "providerSpecificFlag"} {
		if order[field] == nil {
			t.Fatalf("order body lost %q: %v", field, body)
		}
	}
	if order["assetType"] != "equity" || order["price"] != "190.50" || body["broker"] != "alpaca" {
		t.Fatalf("assetType/price/broker on the wire: %v", body)
	}
	if key != "partner-order-123" {
		t.Fatalf("Idempotency-Key = %q", key)
	}
	if _, err := c.PlaceOrder(context.Background(), "acct_1", Order{}, ""); err == nil {
		t.Fatal("missing idempotency key accepted")
	}
}

func TestModifyAndCancelOrder(t *testing.T) {
	var modified map[string]interface{}
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"PATCH /api/v1/accounts/acct_1/orders/o1": func(r *http.Request) (int, string) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &modified)
			return 200, envelope(map[string]interface{}{"action": "modify", "accepted": true, "order": order("o1")}, nil)
		},
		"DELETE /api/v1/accounts/acct_1/orders/o1": func(r *http.Request) (int, string) {
			if r.Header.Get("Idempotency-Key") != "c1" {
				return 400, `{"error":{"message":"key"}}`
			}
			return 200, envelope(map[string]interface{}{"action": "cancel", "accepted": true, "order": order("o1")}, nil)
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	if _, err := c.ModifyOrder(context.Background(), "acct_1", "o1", Order{"price": "10.5", "orderQty": "2", "stopPrice": "9.5"}, "m1"); err != nil {
		t.Fatal(err)
	}
	if m := modified["order"].(map[string]interface{}); m["price"] != "10.5" || m["orderQty"] != "2" || m["stopPrice"] != "9.5" {
		t.Fatalf("modify body = %v", modified)
	}
	if _, err := c.CancelOrder(context.Background(), "acct_1", "o1", "c1"); err != nil {
		t.Fatal(err)
	}
}

func TestPlaceOrderRetriedOn503WithIdempotencyKey(t *testing.T) {
	calls := 0
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
			calls++
			if calls == 1 {
				return 503, `{"error":{"message":"busy"}}`
			}
			if r.Header.Get("Idempotency-Key") != "k-1" {
				return 400, `{}`
			}
			return 200, envelope(map[string]interface{}{"action": "place", "accepted": true, "order": order("o1")}, nil)
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(2))
	tr := c.API.GetConfig().HTTPClient.Transport.(*Transport)
	tr.sleep = func(context.Context, time.Duration) error { return nil }
	if _, err := c.PlaceOrder(context.Background(), "acct_1", Order{"symbol": "AAPL"}, "k-1"); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}
