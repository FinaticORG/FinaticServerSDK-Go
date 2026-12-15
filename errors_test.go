package finatic

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestErrorFieldExtraction(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"error.field", `{"error":{"code":"invalid","message":"m","field":"symbol"}}`, "symbol"},
		{"details.field", `{"error":{"code":"invalid","message":"m","details":{"field":"quantity"}}}`, "quantity"},
		{"fields[].path", `{"error":{"code":"invalid","message":"m","fields":[{"path":"order.side"}]}}`, "order.side"},
		{"422 detail loc", `{"detail":[{"loc":["body","order",0,"type"],"msg":"bad"}]}`, "body.order.0.type"},
		{"details.errors loc", `{"trace_id":"t1","error":{"type":"VALIDATION","code":"VALIDATION_ERROR","message":"Invalid order payload for broker: assetType: Field required","status":422,"details":{"errors":[{"type":"missing","loc":["assetType"],"msg":"Field required"}]}}}`, "assetType"},
		{"none", `{"error":{"code":"x","message":"m"}}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := 400
			if tc.name == "422 detail loc" || tc.name == "details.errors loc" {
				status = 422
			}
			srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
				"POST /api/v1/session/init": func(*http.Request) (int, string) { return status, tc.body },
			})
			c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
			_, err := c.GetToken(context.Background())
			var api *APIError
			if !errors.As(err, &api) {
				t.Fatalf("not an APIError: %v", err)
			}
			if api.Field != tc.want || api.StatusCode != status {
				t.Fatalf("field %q status %d, want %q %d", api.Field, api.StatusCode, tc.want, status)
			}
		})
	}
}

func TestErrorEnvelopeFields(t *testing.T) {
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/session/init": func(*http.Request) (int, string) {
			return 429, `{"error":{"type":"rate_limit","code":"rate_limited","message":"slow down","status":429,"details":{"limit":5}},"trace_id":"tr_1"}`
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	_, err := c.GetToken(context.Background())
	var api *APIError
	if !errors.As(err, &api) {
		t.Fatal(err)
	}
	if api.Code != "rate_limited" || api.Message != "slow down" || api.TraceID != "tr_1" || api.StatusCode != 429 || api.Details["details"] == nil {
		t.Fatalf("%+v", api)
	}
}

func TestNonEnvelopeBodyStillAPIError(t *testing.T) {
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/session/init": func(*http.Request) (int, string) { return 502, `<html>bad gateway</html>` },
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	_, err := c.GetToken(context.Background())
	var api *APIError
	if !errors.As(err, &api) || api.StatusCode != 502 || api.Message == "" {
		t.Fatalf("err = %v (%+v)", err, api)
	}
}

func TestAsAPIErrorOnGeneratedCall(t *testing.T) {
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"GET /api/v1/accounts/a1/orders": func(*http.Request) (int, string) {
			return 400, `{"error":{"code":"bad","message":"nope","field":"limit"},"trace_id":"t9"}`
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	c.SetSession("s")
	_, httpResp, err := c.API.AccountsAPI.ListOrders(c.Context(context.Background()), "a1").Execute()
	var api *APIError
	if !errors.As(AsAPIError(err, httpResp), &api) || api.Field != "limit" || api.StatusCode != 400 || api.TraceID != "t9" {
		t.Fatalf("%v %+v", err, api)
	}
	if AsAPIError(nil, nil) != nil {
		t.Fatal("nil must stay nil")
	}
}
