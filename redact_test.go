package finatic

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClientAndSessionPrintNoSecrets(t *testing.T) {
	c := New("fntc_live_SECRETKEY", WithBaseURL("http://127.0.0.1:1"))
	c.SetSession("sess_SECRET")
	s := Session{SessionID: "sess_SECRET", CompanyID: "co_1", UserID: "u_1", Authenticated: true,
		Raw: SessionResponseData{SessionId: "sess_SECRET"}}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		for _, v := range []interface{}{c, s, &s, []interface{}{s}} {
			out := fmt.Sprintf(verb, v)
			if strings.Contains(out, "SECRET") {
				t.Fatalf("%s of %T leaks: %s", verb, v, out)
			}
		}
	}
	if out := fmt.Sprintf("%+v", s); !strings.Contains(out, "co_1") || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("session form lost its useful fields: %s", out)
	}
}

func TestInvalidPortalURLErrorOmitsURL(t *testing.T) {
	_, err := BuildPortalURL("not a url?session=SECRET", PortalOptions{})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnknownEnumValueIsKept(t *testing.T) {
	var status FDXOrderStatus
	if err := json.Unmarshal([]byte(`"SOME_NEW_STATUS"`), &status); err != nil {
		t.Fatal(err)
	}
	if status != "SOME_NEW_STATUS" || status.IsValid() {
		t.Fatalf("status = %q valid=%v", status, status.IsValid())
	}
	var known FDXOrderStatus
	if err := json.Unmarshal([]byte(`"FILLED"`), &known); err != nil || !known.IsValid() {
		t.Fatalf("known = %q %v", known, err)
	}
}

func TestRealtimeEventsWithoutIDAreNotDeduped(t *testing.T) {
	h := newHarness(t)
	var col collector
	h.rc.Subscribe(SubscribeOptions{}, col.handle)
	s := h.nextSocket()
	s.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	s.recv(eventFrame(11, "s1", ""))
	s.recv(eventFrame(12, "s1", ""))
	waitFor(t, "2 events", func() bool { return col.count() == 2 })
}

func TestRealtimeReportsPersistentConnectFailure(t *testing.T) {
	h := newHarness(t)
	h.ticketErr = func(n int) error {
		if n <= RealtimeConnectFailureReport+1 {
			return errors.New("connection refused")
		}
		return nil
	}
	var mu sync.Mutex
	var reported []*RealtimeError
	h.rc.OnError(func(e *RealtimeError) { mu.Lock(); reported = append(reported, e); mu.Unlock() })
	h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
	s := h.nextSocket()
	s.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	mu.Lock()
	defer mu.Unlock()
	if len(reported) != 1 || reported[0].Code != "connect_failed" {
		t.Fatalf("reported %+v", reported)
	}
}

func TestSlowSocketWriteDoesNotBlockTheClient(t *testing.T) {
	h := newHarness(t)
	h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
	s := h.nextSocket()
	// The ticket goes out as the first message; only block writes after it, or
	// the connect itself waits on the blocked write and never reaches "open".
	waitFor(t, "auth frame written", func() bool { return len(s.sent("auth")) == 1 })
	s.mu.Lock()
	s.block = make(chan struct{})
	s.mu.Unlock()
	s.recv(readyFrame) // queues the subscribe frame; its write blocks
	h.waitStatus(RealtimeOpen)
	done := make(chan struct{})
	go func() {
		_ = h.rc.Status()
		h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("client blocked behind a socket write")
	}
	close(s.block)
}
