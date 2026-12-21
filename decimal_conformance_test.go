package finatic

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/FinaticORG/FinaticServerSDK-Go/openapi"
)

// The decimal rule (COV15-04): testdata/conformance/decimal.json through every real decode and encode
// path. Money, price, quantity, balance, fee and rate values never pass through float64: REST models
// (typed Decimal, and untyped maps holding json.Number), the webhook decode, the realtime event decode,
// and the order body writer keep every digit. The vectors are a byte-identical copy of
// FinaticORG/.github sdk-conformance/decimal.json; a failure here is a bug in the SDK.

type decimalVectors struct {
	Parse []struct {
		Name   string            `json:"name"`
		JSON   string            `json:"json"`
		Field  string            `json:"field"`
		Fields map[string]string `json:"fields"`
		Path   []interface{}     `json:"path"`
		Expect string            `json:"expect"`
	} `json:"parse"`
	Serialize []struct {
		Name             string `json:"name"`
		Value            string `json:"value"`
		ExpectWireNumber string `json:"expect_wire_number"`
	} `json:"serialize"`
	SerializeFloat []struct {
		Name             string `json:"name"`
		Double           string `json:"double"`
		ExpectWireNumber string `json:"expect_wire_number"`
	} `json:"serialize_float"`
	SerializeFloatReject []string `json:"serialize_float_reject"`
}

type decimalCase struct {
	Name, JSON, Field string
	Fields            map[string]string
	Path              []interface{}
	Expect            string
}

func decimalCases(t *testing.T) []decimalCase {
	t.Helper()
	var v decimalVectors
	loadVectors(t, "decimal.json", &v)
	if len(v.Parse) == 0 || len(v.Serialize) == 0 {
		t.Fatal("no decimal vectors")
	}
	var out []decimalCase
	for _, c := range v.Parse {
		out = append(out, decimalCase{c.Name, c.JSON, c.Field, c.Fields, c.Path, c.Expect})
	}
	return out
}

// want is [(field, expected)] for the case; a path case uses the field "legs[0].quantity".
func (c decimalCase) want() map[string]string {
	if c.Fields != nil {
		return c.Fields
	}
	if c.Path != nil {
		return map[string]string{"path": c.Expect}
	}
	return map[string]string{c.Field: c.Expect}
}

// sameValue compares as decimal values (1.50 equals 1.5), exactly, never through a float.
func sameValue(t *testing.T, what, got, want string) {
	t.Helper()
	g, ok1 := new(big.Rat).SetString(got)
	w, ok2 := new(big.Rat).SetString(want)
	if !ok1 || !ok2 || g.Cmp(w) != 0 {
		t.Fatalf("%s = %q, want the decimal value %s", what, got, want)
	}
}

func members(vector string) string {
	return strings.TrimSuffix(strings.TrimPrefix(vector, "{"), "}")
}

func keysOf(t *testing.T, vector string) map[string]bool {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(vector), &m); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

// rawMembers renders base members (skipping those the vector sets) so the vector's digits are spliced as text.
func rawMembers(base [][2]string, skip map[string]bool) string {
	var parts []string
	for _, kv := range base {
		if !skip[kv[0]] {
			parts = append(parts, `"`+kv[0]+`":`+kv[1])
		}
	}
	return strings.Join(parts, ",")
}

var legBase = [][2]string{{"assetType", `"equity"`}, {"legIndex", "0"}, {"securityId", `"AAPL"`}, {"securityIdType", `"ticker"`}, {"side", `"buy"`}, {"quantity", "1"}}
var fillBase = [][2]string{{"assetType", `"equity"`}, {"executedAt", `"2026-12-12T15:00:00Z"`}, {"fillId", `"f1"`}, {"orderId", `"o1"`}, {"price", "1"}, {"quantity", "1"}, {"securityId", `"AAPL"`}, {"securityIdType", `"ticker"`}, {"side", `"buy"`}}
var balanceBase = [][2]string{{"accountId", `"acct_1"`}, {"balanceId", `"b1"`}, {"balanceType", `"CURRENT"`}}

func text(d *Decimal, s *string) string {
	if d != nil {
		return d.String()
	}
	if s != nil {
		return *s
	}
	return "<nil>"
}

func TestRESTModelDecodeKeepsEveryDigit(t *testing.T) {
	for _, c := range decimalCases(t) {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			keys := keysOf(t, c.JSON)
			got := map[string]string{}
			switch {
			case c.Path != nil: // order legs[0].quantity, through PlaceOrder
				leg := strings.Replace(c.JSON, `"legs":[{`, `"legs":[{`+rawMembers(legBase, map[string]bool{"quantity": true})+",", 1)
				body := `{"accountId":"acct_1","orderId":"o1","status":"filled",` + members(leg) + `}`
				srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
					"POST /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
						return 200, envelope(map[string]interface{}{"action": "place", "accepted": true, "order": json.RawMessage(body)}, nil)
					},
				})
				cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
				res, err := cl.PlaceOrder(context.Background(), "acct_1", Order{"symbol": "AAPL"}, "key-1")
				if err != nil {
					t.Fatal(err)
				}
				got["path"] = res.Order.Legs[0].Quantity.String()
			case keys["limitPrice"] || keys["stopPrice"]:
				body := `{"accountId":"acct_1","orderId":"o1","status":"filled","legs":[{` + rawMembers(legBase, keys) + "," + members(c.JSON) + `}]}`
				srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
					"POST /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
						return 200, envelope(map[string]interface{}{"action": "place", "accepted": true, "order": json.RawMessage(body)}, nil)
					},
				})
				cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
				res, err := cl.PlaceOrder(context.Background(), "acct_1", Order{"symbol": "AAPL"}, "key-1")
				if err != nil {
					t.Fatal(err)
				}
				leg := res.Order.Legs[0]
				if keys["limitPrice"] {
					got["limitPrice"] = leg.LimitPrice.Get().String()
				}
				if keys["stopPrice"] {
					got["stopPrice"] = leg.StopPrice.Get().String()
				}
			case keys["balance"]:
				body := `[{` + rawMembers(balanceBase, nil) + "," + strings.Replace(members(c.JSON), `"balance"`, `"currentBalance"`, 1) + `}]`
				srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
					"GET /api/v1/accounts/acct_1/balances": func(r *http.Request) (int, string) {
						return 200, envelope(json.RawMessage(body), nil)
					},
				})
				cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
				env, _, err := cl.API.AccountsAPI.ListBalances(cl.Context(context.Background()), "acct_1").Execute()
				if err != nil {
					t.Fatal(err)
				}
				cb := env.Success.Get().Data[0].CurrentBalance.Get()
				got["balance"] = text(cb.Decimal, cb.String)
			default: // a fill: price, quantity, commission
				body := `[{` + rawMembers(fillBase, keys) + "," + members(c.JSON) + `}]`
				srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
					"GET /api/v1/accounts/acct_1/fills": func(r *http.Request) (int, string) {
						return 200, envelope(json.RawMessage(body), nil)
					},
				})
				cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
				env, _, err := cl.API.AccountsAPI.ListFills(cl.Context(context.Background()), "acct_1").Execute()
				if err != nil {
					t.Fatal(err)
				}
				f := env.Success.Get().Data[0]
				if keys["price"] {
					got["price"] = text(f.Price.Decimal, f.Price.String)
				}
				if keys["quantity"] {
					got["quantity"] = text(f.Quantity.Decimal, f.Quantity.String)
				}
				if keys["commission"] {
					cm := f.Commission.Get()
					got["commission"] = text(cm.Decimal, cm.String)
				}
			}
			for field, want := range c.want() {
				sameValue(t, field, got[field], want)
			}
		})
	}
}

// numberAt reads the vector's field out of untyped decoded data; it must be a json.Number or a string, never a float64.
func numberAt(t *testing.T, data interface{}, c decimalCase, field string) string {
	t.Helper()
	cur := data
	steps := []interface{}{field}
	if c.Path != nil {
		steps = c.Path
	}
	for _, s := range steps {
		switch k := s.(type) {
		case string:
			cur = cur.(map[string]interface{})[k]
		case float64: // an array index in the vector file itself
			cur = cur.([]interface{})[int(k)]
		}
	}
	switch v := cur.(type) {
	case json.Number:
		return v.String()
	case string:
		return v
	}
	t.Fatalf("%s decoded as %T (%v): a number in untyped data must keep its digits", field, cur, cur)
	return ""
}

func TestUntypedRESTDataKeepsEveryDigit(t *testing.T) {
	for _, c := range decimalCases(t) {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
				"GET /api/v1/integrations/alpaca/order-schema": func(r *http.Request) (int, string) {
					return 200, envelope(json.RawMessage(c.JSON), nil)
				},
			})
			cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
			env, _, err := cl.API.IntegrationsAPI.GetPublicOrderSchema(cl.Context(context.Background()), "alpaca").Execute()
			if err != nil {
				t.Fatal(err)
			}
			data := env.Success.Get().Data
			for field, want := range c.want() {
				sameValue(t, field, numberAt(t, interface{}(data), c, field), want)
			}
		})
	}
}

func signedWebhook(t *testing.T, dataMembers string) ([]byte, http.Header, string) {
	t.Helper()
	f := loadFixtures(t)
	var base map[string]json.RawMessage
	if err := json.Unmarshal([]byte(f.Fixtures[0].Body), &base); err != nil {
		t.Fatal(err)
	}
	delete(base, "data")
	var parts []string
	for k, v := range base {
		parts = append(parts, `"`+k+`":`+string(v))
	}
	body := `{` + strings.Join(parts, ",") + `,"data":{` + dataMembers + `}}`
	return []byte(body), http.Header{"Finatic-Signature": {sign(f.Secret, body)}}, f.Secret
}

func TestWebhookDecodeKeepsEveryDigit(t *testing.T) {
	for _, c := range decimalCases(t) {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			body, header, secret := signedWebhook(t, members(c.JSON))
			event, err := VerifyWebhook(body, header, secret, WithTolerance(0))
			if err != nil {
				t.Fatal(err)
			}
			for field, want := range c.want() {
				sameValue(t, field, numberAt(t, interface{}(event.Data), c, field), want)
			}
		})
	}
}

func TestRealtimeEventDecodeKeepsEveryDigit(t *testing.T) {
	for _, c := range decimalCases(t) {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			h := newHarness(t)
			var mu sync.Mutex
			var got []RealtimeMessage
			h.rc.Subscribe(SubscribeOptions{}, func(m RealtimeMessage) { mu.Lock(); got = append(got, m); mu.Unlock() })
			s := h.nextSocket()
			s.recv(`{"type":"ready","latestSequence":1,"heartbeatSeconds":30.5}`)
			// the event lacks the webhook's required fields: the lenient decode path
			s.recv(`{"type":"event","sequence":2,"subscriptionId":"s1","event":{"eventId":"e1","eventType":"order.filled","data":{` + members(c.JSON) + `}}}`)
			// and a complete event: the strict path
			s.recv(`{"type":"event","sequence":3,"subscriptionId":"s1","event":{"companyAccountId":"c","createdAt":"2026-12-12T12:00:00Z","environment":"live","eventId":"e2","eventType":"order.filled","resource":{"resourceType":"order","resourceId":"o"},"data":{` + members(c.JSON) + `}}}`)
			waitFor(t, "2 events", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 2 })
			for i, m := range got {
				for field, want := range c.want() {
					sameValue(t, field+" (event "+string(rune('1'+i))+")", numberAt(t, interface{}(m.Event.Data), c, field), want)
				}
			}
		})
	}
}

func TestOrderBodyWritesTheExactDigits(t *testing.T) {
	var v decimalVectors
	loadVectors(t, "decimal.json", &v)
	for _, c := range v.Serialize {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			var wire string
			srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
				"POST /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
					raw, _ := io.ReadAll(r.Body)
					wire = string(raw)
					return 200, envelope(map[string]interface{}{"action": "place", "accepted": true, "order": order("o1")}, nil)
				},
			})
			cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
			price, err := NewDecimal(c.Value)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := cl.PlaceOrder(context.Background(), "acct_1", Order{"symbol": "AAPL", "orderType": "limit", "price": price}, "key-1"); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(wire, `"price":`+c.ExpectWireNumber) {
				t.Fatalf("wire %s does not carry the number %s", wire, c.ExpectWireNumber)
			}
		})
	}
}

func placeWire(t *testing.T, body Order) (string, error) {
	t.Helper()
	var wire string
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/accounts/acct_1/orders": func(r *http.Request) (int, string) {
			raw, _ := io.ReadAll(r.Body)
			wire = string(raw)
			return 200, envelope(map[string]interface{}{"action": "place", "accepted": true, "order": order("o1")}, nil)
		},
	})
	cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
	_, err := cl.PlaceOrder(context.Background(), "acct_1", body, "key-1")
	return wire, err
}

// Floats are accepted on input and converted by the shortest round-trip rule (decimal-rule.md, Floats).
func TestNativeFloatIsWrittenAsShortestDigits(t *testing.T) {
	var v decimalVectors
	loadVectors(t, "decimal.json", &v)
	if len(v.SerializeFloat) < 10 {
		t.Fatal("no float vectors")
	}
	for _, c := range v.SerializeFloat {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			f, err := strconv.ParseFloat(c.Double, 64)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := placeWire(t, Order{"symbol": "AAPL", "price": f, "legs": []interface{}{map[string]interface{}{"quantity": f}}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(wire, `"price":`+c.ExpectWireNumber+`,`) && !strings.Contains(wire, `"price":`+c.ExpectWireNumber+`}`) {
				t.Fatalf("wire %s does not carry price %s", wire, c.ExpectWireNumber)
			}
			if !strings.Contains(wire, `"quantity":`+c.ExpectWireNumber+`}`) {
				t.Fatalf("wire %s does not carry nested quantity %s", wire, c.ExpectWireNumber)
			}
		})
	}
	for _, text := range v.SerializeFloatReject {
		f, _ := strconv.ParseFloat(text, 64)
		if _, err := placeWire(t, Order{"symbol": "AAPL", "price": f}); err == nil {
			t.Fatalf("%s was not rejected", text)
		}
	}
	if d, err := DecimalFromFloat(0.1); err != nil || d != "0.1" {
		t.Fatalf("DecimalFromFloat(0.1) = %q, %v", d, err)
	}
	if v, _ := openapi.ExactAmounts(float32(0.1)); v != Decimal("0.1") {
		t.Fatalf("float32 0.1 = %v", v)
	}
}

// A number the SDK decoded and a caller writes back keeps its digits (json.Number round-trips as a number).
func TestDecodedUntypedNumberWritesBackExactly(t *testing.T) {
	var m map[string]interface{}
	if err := unmarshalExact([]byte(`{"p":12345678901234567.89,"q":0.1000000000000000055511}`), &m); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(m)
	if err != nil || string(out) != `{"p":12345678901234567.89,"q":0.1000000000000000055511}` {
		t.Fatalf("%s %v", out, err)
	}
	if err := unmarshalExact([]byte(`{"a":1} x`), &m); err == nil {
		t.Fatal("trailing data accepted")
	}
}

func TestConformanceCopyHasDecimalVectors(t *testing.T) {
	if _, err := os.Stat(filepath.Join("testdata", "conformance", "decimal.json")); err != nil {
		t.Fatal(err)
	}
}
