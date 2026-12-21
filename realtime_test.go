package finatic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSocket is a scripted RealtimeSocket: tests push server frames with
// recv/closeWith and inspect what the client wrote.
type fakeSocket struct {
	in     chan item
	mu     sync.Mutex
	writes []map[string]interface{}
	closed bool
	block  chan struct{} // when set, Write waits for it to close
}

func newFakeSocket() *fakeSocket { return &fakeSocket{in: make(chan item, 64)} }

func (f *fakeSocket) Read(ctx context.Context) ([]byte, error) {
	select {
	case it := <-f.in:
		return it.data, it.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *fakeSocket) Write(_ context.Context, data []byte) error {
	f.mu.Lock()
	block := f.block
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	var m map[string]interface{}
	_ = json.Unmarshal(data, &m)
	f.mu.Lock()
	f.writes = append(f.writes, m)
	f.mu.Unlock()
	return nil
}

func (f *fakeSocket) Close(int, string) error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeSocket) recv(frame string)  { f.in <- item{data: []byte(frame)} }
func (f *fakeSocket) closeWith(code int) { f.in <- item{err: &CloseError{Code: code}} }

func (f *fakeSocket) sent(typ string) []map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]interface{}
	for _, w := range f.writes {
		if w["type"] == typ {
			out = append(out, w)
		}
	}
	return out
}

type rtHarness struct {
	t         *testing.T
	rc        *RealtimeClient
	mu        sync.Mutex
	sockets   []*fakeSocket
	urls      []string
	tickets   int
	ticketErr func(n int) error
	sleeps    []time.Duration
	tickC     chan time.Time
	sockCh    chan *fakeSocket
}

func newHarness(t *testing.T) *rtHarness {
	h := &rtHarness{t: t, tickC: make(chan time.Time, 8), sockCh: make(chan *fakeSocket, 16)}
	h.rc = NewRealtimeClient(func(context.Context) (RealtimeTicket, error) {
		h.mu.Lock()
		h.tickets++
		n := h.tickets
		h.mu.Unlock()
		if h.ticketErr != nil {
			if err := h.ticketErr(n); err != nil {
				return RealtimeTicket{}, err
			}
		}
		return RealtimeTicket{Ticket: fmt.Sprintf("t %d", n), URL: "wss://rt.example/ws"}, nil
	}, WithSocketDialer(func(_ context.Context, url string) (RealtimeSocket, error) {
		s := newFakeSocket()
		h.mu.Lock()
		h.sockets = append(h.sockets, s)
		h.urls = append(h.urls, url)
		h.mu.Unlock()
		h.sockCh <- s
		return s, nil
	}))
	h.rc.random = func() float64 { return 0.5 }
	h.rc.sleep = func(ctx context.Context, d time.Duration) error {
		h.mu.Lock()
		h.sleeps = append(h.sleeps, d)
		h.mu.Unlock()
		return nil
	}
	h.rc.newTicker = func(time.Duration) (<-chan time.Time, func()) { return h.tickC, func() {} }
	t.Cleanup(h.rc.Close)
	return h
}

func (h *rtHarness) nextSocket() *fakeSocket {
	h.t.Helper()
	select {
	case s := <-h.sockCh:
		return s
	case <-time.After(3 * time.Second):
		h.t.Fatal("no socket dialed")
		return nil
	}
}

func (h *rtHarness) waitStatus(want RealtimeStatus) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if h.rc.Status() == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	h.t.Fatalf("status %q, want %q", h.rc.Status(), want)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func eventFrame(seq int, sub, eventID string) string {
	return fmt.Sprintf(`{"type":"event","sequence":%d,"subscriptionId":%q,"event":{"companyAccountId":"c","createdAt":"2026-12-12T12:00:00Z","environment":"live","eventId":%q,"eventType":"order.created","resource":{"resourceType":"order","resourceId":"o"}}}`, seq, sub, eventID)
}

const readyFrame = `{"type":"ready","heartbeatSeconds":30,"latestSequence":10}`

type collector struct {
	mu   sync.Mutex
	msgs []RealtimeMessage
}

func (c *collector) handle(m RealtimeMessage) { c.mu.Lock(); c.msgs = append(c.msgs, m); c.mu.Unlock() }
func (c *collector) count() int               { c.mu.Lock(); defer c.mu.Unlock(); return len(c.msgs) }

func TestRealtimeReadyEventDedupeAndUnsubscribe(t *testing.T) {
	h := newHarness(t)
	var col collector
	var statuses []RealtimeStatus
	var smu sync.Mutex
	h.rc.OnStatusChange(func(s RealtimeStatus, _ *RealtimeError) { smu.Lock(); statuses = append(statuses, s); smu.Unlock() })
	unsub := h.rc.Subscribe(SubscribeOptions{Events: []string{"order.created"}, Accounts: []string{"a1"}}, col.handle)
	s := h.nextSocket()
	if h.urls[0] != "wss://rt.example/ws" || strings.Contains(h.urls[0], "ticket") {
		t.Fatalf("url %q", h.urls[0])
	}
	// The auth frame is written just after the dial returns, so wait for it.
	waitFor(t, "auth frame", func() bool { return len(s.sent("auth")) == 1 })
	if auth := s.sent("auth"); len(auth) != 1 || auth[0]["ticket"] != "t 1" {
		t.Fatalf("auth frames %v", auth)
	}
	s.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	sub := s.sent("subscribe")
	if len(sub) != 1 || sub[0]["subscriptionId"] != "s1" || sub[0]["eventTypes"] == nil || sub[0]["accountIds"] == nil {
		t.Fatalf("subscribe frames %v", sub)
	}
	s.recv(eventFrame(11, "s1", "e1"))
	s.recv(eventFrame(12, "s1", "e1")) // duplicate
	s.recv(eventFrame(13, "s1", "e2"))
	waitFor(t, "2 events", func() bool { return col.count() == 2 })
	time.Sleep(20 * time.Millisecond)
	if col.count() != 2 || col.msgs[0].Event.EventId != "e1" || col.msgs[1].Sequence != 13 {
		t.Fatalf("msgs %+v", col.msgs)
	}
	unsub()
	h.waitStatus(RealtimeClosed)
	waitFor(t, "socket closed", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.closed })
	smu.Lock()
	defer smu.Unlock()
	if statuses[0] != RealtimeConnecting || statuses[len(statuses)-1] != RealtimeClosed {
		t.Fatalf("statuses %v", statuses)
	}
}

func TestRealtimeReconnectResumesWithLastSequence(t *testing.T) {
	h := newHarness(t)
	var col collector
	h.rc.Subscribe(SubscribeOptions{}, col.handle)
	s1 := h.nextSocket()
	s1.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	s1.recv(eventFrame(15, "s1", "e1"))
	waitFor(t, "event", func() bool { return col.count() == 1 })
	s1.closeWith(1006)
	s2 := h.nextSocket()
	if h.tickets != 2 {
		t.Fatalf("tickets %d: a fresh ticket is needed on every connect", h.tickets)
	}
	s2.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	waitFor(t, "resume", func() bool { return len(s2.sent("resume")) == 1 })
	if got := s2.sent("resume")[0]["fromSequence"]; got != float64(15) {
		t.Fatalf("resume from %v", got)
	}
	if len(s2.sent("subscribe")) != 1 {
		t.Fatal("subscriptions not replayed")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.sleeps) != 1 || h.sleeps[0] != 250*time.Millisecond { // 0.5 * 500ms ceiling
		t.Fatalf("sleeps %v", h.sleeps)
	}
}

func TestRealtimeResumeGapAndServerError(t *testing.T) {
	h := newHarness(t)
	var col collector
	var gaps []RealtimeResumeGap
	var errs []*RealtimeError
	var mu sync.Mutex
	h.rc.OnResumeGap(func(g RealtimeResumeGap) { mu.Lock(); gaps = append(gaps, g); mu.Unlock() })
	h.rc.OnError(func(e *RealtimeError) { mu.Lock(); errs = append(errs, e); mu.Unlock() })
	h.rc.Subscribe(SubscribeOptions{}, col.handle)
	s := h.nextSocket()
	s.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	s.recv(`{"type":"resume_gap","fromSequence":11,"earliestSequence":40,"latestSequence":50}`)
	s.recv(`{"type":"error","code":"rate_limited","message":"slow"}`)
	waitFor(t, "gap+error", func() bool { mu.Lock(); defer mu.Unlock(); return len(gaps) == 1 && len(errs) == 1 })
	if gaps[0].Action != "refresh_via_rest" || gaps[0].LatestSequence != 50 || errs[0].Code != "rate_limited" {
		t.Fatalf("%+v %+v", gaps, errs[0])
	}
	// invalid_subscription drops that subscription (the last one: socket closes).
	s.recv(`{"type":"error","code":"invalid_subscription","message":"bad","requestId":"s1"}`)
	h.waitStatus(RealtimeClosed)
}

func TestRealtimeHandlerPanicGoesToOnError(t *testing.T) {
	h := newHarness(t)
	var got *RealtimeError
	var mu sync.Mutex
	h.rc.OnError(func(e *RealtimeError) { mu.Lock(); got = e; mu.Unlock() })
	h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) { panic("boom") })
	s := h.nextSocket()
	s.recv(readyFrame)
	s.recv(eventFrame(11, "s1", "e1"))
	waitFor(t, "error", func() bool { mu.Lock(); defer mu.Unlock(); return got != nil })
	if got.Code != "handler_error" || !strings.Contains(got.Message, "boom") {
		t.Fatalf("%+v", got)
	}
	if h.rc.Status() != RealtimeOpen {
		t.Fatalf("status %q", h.rc.Status())
	}
}

func TestRealtimeFatalCloseCodes(t *testing.T) {
	for _, code := range []int{4400, 4403} {
		h := newHarness(t)
		var col collector
		h.rc.Subscribe(SubscribeOptions{}, col.handle)
		s := h.nextSocket()
		s.recv(readyFrame)
		h.waitStatus(RealtimeOpen)
		s.closeWith(code)
		h.waitStatus(RealtimeFailed)
		if e := h.rc.Err(); e == nil || e.Code != fmt.Sprint(code) {
			t.Fatalf("code %d err %+v", code, e)
		}
		select {
		case <-h.sockCh:
			t.Fatal("reconnected after fatal close")
		case <-time.After(30 * time.Millisecond):
		}
	}
}

func TestRealtimeCloseNormalAndReticket(t *testing.T) {
	h := newHarness(t)
	var col collector
	h.rc.Subscribe(SubscribeOptions{}, col.handle)
	s := h.nextSocket()
	s.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	s.closeWith(1000)
	h.waitStatus(RealtimeClosed)

	// 4401 on a fresh connect: one immediate re-ticket with no backoff.
	h2 := newHarness(t)
	h2.rc.Subscribe(SubscribeOptions{}, col.handle)
	s2 := h2.nextSocket()
	s2.closeWith(4401)
	h2.nextSocket()
	h2.mu.Lock()
	defer h2.mu.Unlock()
	if h2.tickets != 2 || len(h2.sleeps) != 1 || h2.sleeps[0] != 0 {
		t.Fatalf("tickets %d sleeps %v", h2.tickets, h2.sleeps)
	}
}

func TestRealtimeTicketFailure(t *testing.T) {
	// Fatal HTTP status.
	h := newHarness(t)
	h.ticketErr = func(int) error { return &APIError{StatusCode: 403, Message: "no"} }
	h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
	h.waitStatus(RealtimeFailed)
	if e := h.rc.Err(); e == nil || e.Code != "403" {
		t.Fatalf("%+v", e)
	}

	// 503 and network errors back off and retry.
	h2 := newHarness(t)
	h2.ticketErr = func(n int) error {
		switch n {
		case 1:
			return &APIError{StatusCode: 503}
		case 2:
			return errors.New("connection refused")
		}
		return nil
	}
	h2.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
	s := h2.nextSocket()
	s.recv(readyFrame)
	h2.waitStatus(RealtimeOpen)
	h2.mu.Lock()
	defer h2.mu.Unlock()
	if len(h2.sleeps) != 2 || h2.sleeps[0] != 250*time.Millisecond || h2.sleeps[1] != 500*time.Millisecond {
		t.Fatalf("sleeps %v", h2.sleeps)
	}
}

func TestRealtimePingAndMissedPongs(t *testing.T) {
	h := newHarness(t)
	h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
	s := h.nextSocket()
	s.recv(readyFrame)
	h.waitStatus(RealtimeOpen)
	h.tickC <- time.Now()
	waitFor(t, "ping 1", func() bool { return len(s.sent("ping")) == 1 })
	s.recv(`{"type":"pong"}`)
	time.Sleep(20 * time.Millisecond)
	h.tickC <- time.Now()
	waitFor(t, "ping 2", func() bool { return len(s.sent("ping")) == 2 })
	h.tickC <- time.Now() // 1 missed
	waitFor(t, "ping 3", func() bool { return len(s.sent("ping")) == 3 })
	h.tickC <- time.Now() // 2 missed: reconnect
	s2 := h.nextSocket()
	if s2 == s {
		t.Fatal("same socket")
	}
}

func TestClientRealtimeNeedsSession(t *testing.T) {
	c := New("k", WithMaxRetries(0))
	if _, err := c.Realtime(); err == nil {
		t.Fatal("expected error before StartSession")
	}
	c.SetSession("s")
	if rc, err := c.Realtime(); err != nil || rc.Status() != RealtimeIdle {
		t.Fatalf("%v %v", rc, err)
	}
}

func TestParseSequence(t *testing.T) {
	for raw, want := range map[string]bool{"0": true, "42": true, "-1": false, "1.5": false, "1.0": false, "true": false, `"7"`: false, "null": false, "": false} {
		if _, ok := parseSequence(json.RawMessage(raw)); ok != want {
			t.Errorf("parseSequence(%q) ok=%v, want %v", raw, ok, want)
		}
	}
}

func TestSendPacerWait(t *testing.T) {
	p := &sendPacer{limit: 2}
	if p.wait() != 0 {
		t.Fatal("empty history must not wait")
	}
	now := time.Now()
	p.sentAt = []time.Time{now.Add(-time.Second), now}
	if w := p.wait(); w <= 0 || w > time.Second+realtimePacingMargin {
		t.Fatalf("wait %v, want within the window of the older of the last two sends", w)
	}
	p.sentAt = []time.Time{now.Add(-2 * time.Second), now.Add(-2 * time.Second)}
	if p.wait() != 0 {
		t.Fatal("old sends must not delay")
	}
}

func TestRealtimeEventWithMissingWebhookFieldsIsDelivered(t *testing.T) {
	h := newHarness(t)
	var got []RealtimeMessage
	var mu sync.Mutex
	h.rc.Subscribe(SubscribeOptions{}, func(m RealtimeMessage) { mu.Lock(); got = append(got, m); mu.Unlock() })
	s := h.nextSocket()
	s.recv(`{"type":"ready","latestSequence":1}`)
	s.recv(`{"type":"event","sequence":2,"subscriptionId":"s1","event":{"eventId":"e1","eventType":"order.filled"}}`)
	s.recv(`{"type":"event","sequence":true,"subscriptionId":"s1","event":{"eventId":"e2"}}`)
	waitFor(t, "delivery", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 1 })
	if got[0].Event.EventId != "e1" || got[0].Event.EventType != "order.filled" || len(got[0].Raw) == 0 {
		t.Fatalf("unexpected message %+v", got[0])
	}
}
