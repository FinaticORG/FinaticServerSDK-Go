package finatic

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type fixtureFile struct {
	Secret          string `json:"secret"`
	SecondarySecret string `json:"secondarySecret"`
	WrongSecret     string `json:"wrongSecret"`
	Fixtures        []struct {
		Name    string            `json:"name"`
		Body    string            `json:"body"`
		Headers map[string]string `json:"headers"`
		SentAt  int64             `json:"sentAt"`
	} `json:"fixtures"`
	Cases []struct {
		Name           string            `json:"name"`
		Fixture        string            `json:"fixture"`
		Secrets        []string          `json:"secrets"`
		Now            int64             `json:"now"`
		Tolerance      int64             `json:"tolerance"`
		RemoveHeaders  []string          `json:"removeHeaders"`
		SetHeaders     map[string]string `json:"setHeaders"`
		BodySuffix     string            `json:"bodySuffix"`
		HeaderNameCase string            `json:"headerNameCase"`
		Expect         string            `json:"expect"`
	} `json:"cases"`
}

func loadFixtures(t *testing.T) fixtureFile {
	t.Helper()
	raw, err := os.ReadFile("tests/fixtures/webhook-signature-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixtureFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Fixtures) == 0 || len(f.Cases) == 0 {
		t.Fatal("no fixtures/cases")
	}
	return f
}

func reason(err error) string {
	var verr *WebhookVerificationError
	if errors.As(err, &verr) {
		return verr.Reason
	}
	return ""
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyWebhookSharedCases(t *testing.T) {
	f := loadFixtures(t)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var fx = -1
			for i := range f.Fixtures {
				if f.Fixtures[i].Name == c.Fixture {
					fx = i
				}
			}
			if fx < 0 {
				t.Fatalf("unknown fixture %s", c.Fixture)
			}
			src := f.Fixtures[fx]
			headers := map[string]string{}
			for k, v := range src.Headers {
				headers[k] = v
			}
			for _, k := range c.RemoveHeaders {
				delete(headers, k)
			}
			for k, v := range c.SetHeaders {
				headers[k] = v
			}
			h := http.Header{}
			for k, v := range headers {
				switch c.HeaderNameCase {
				case "lower":
					k = strings.ToLower(k)
				case "upper":
					k = strings.ToUpper(k)
				}
				h[k] = []string{v} // not canonicalized on purpose
			}
			body := []byte(src.Body + c.BodySuffix)
			now := time.Unix(c.Now, 0)
			event, err := VerifyWebhookSecrets(body, h, c.Secrets,
				WithTolerance(time.Duration(c.Tolerance)*time.Second), WithNow(func() time.Time { return now }))
			if c.Expect == "ok" {
				if err != nil {
					t.Fatalf("want ok, got %v", err)
				}
				if event.EventId == "" || event.EventType == "" || !event.IsKnownEventType() {
					t.Fatalf("event not decoded: %+v", event)
				}
				return
			}
			if got := reason(err); got != c.Expect {
				t.Fatalf("reason = %q (err %v), want %q", got, err, c.Expect)
			}
		})
	}
}

func TestVerifyWebhookSingleSecretWrapper(t *testing.T) {
	f := loadFixtures(t)
	fx := f.Fixtures[0]
	h := http.Header{}
	for k, v := range fx.Headers {
		h[k] = []string{v}
	}
	now := time.Unix(fx.SentAt, 0)
	if _, err := VerifyWebhook([]byte(fx.Body), h, f.Secret, WithNow(func() time.Time { return now })); err != nil {
		t.Fatal(err)
	}
	if !VerifyWebhookSignature([]byte(fx.Body), fx.Headers["Finatic-Signature"], f.Secret) {
		t.Fatal("VerifyWebhookSignature rejected the v1 fixture")
	}
	if _, err := VerifyWebhook([]byte(`{}`), http.Header{}, ""); err == nil {
		t.Fatal("empty secret must fail")
	}
}

func TestVerifyWebhookUnknownEventTypeAccepted(t *testing.T) {
	secret := "whsec_test"
	body := `{"companyAccountId":"c","createdAt":"2026-12-12T15:04:05Z","environment":"live","eventId":"evt_1","eventType":"account.future.thing","resource":{"resourceId":"r","resourceType":"x"},"newField":1}`
	event, err := VerifyWebhook([]byte(body), http.Header{"Finatic-Signature": {sign(secret, body)}}, secret)
	if err != nil {
		t.Fatal(err)
	}
	if event.IsKnownEventType() {
		t.Fatal("future event type reported as known")
	}
	if event.AdditionalProperties["newField"] == nil {
		t.Fatal("unknown field dropped")
	}
}

func TestVerifyWebhookInvalidPayload(t *testing.T) {
	secret := "whsec_test"
	for name, tc := range map[string]struct{ body, want string }{
		"not json":  {`not json`, ReasonInvalidPayload},
		"array":     {`[1,2]`, ReasonInvalidPayload},
		"bad model": {`{"createdAt":"2026-12-12T15:04:05Z","eventId":"e"}`, ReasonInvalidPayload},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := VerifyWebhook([]byte(tc.body), http.Header{"Finatic-Signature": {sign(secret, tc.body)}}, secret)
			if reason(err) != tc.want {
				t.Fatalf("reason = %q (%v), want %q", reason(err), err, tc.want)
			}
		})
	}
}
