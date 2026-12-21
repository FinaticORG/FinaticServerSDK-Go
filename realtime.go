// Hand-written (not generated).

package finatic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Realtime is beta: it is rolling out and may not be enabled on every
// environment yet. Use it for live screens; keep webhooks for your backend and
// REST for the first load and for recovery after OnResumeGap.

// Realtime protocol constants shared by every Finatic SDK.
const (
	RealtimePingInterval = 30 * time.Second
	RealtimeMaxMissed    = 2
	RealtimeBackoffBase  = 500 * time.Millisecond
	RealtimeBackoffMax   = 30 * time.Second
	// RealtimeConnectFailureReport is how many connection attempts in a row
	// may fail (ticket or dial) before OnError hears about it. Retrying goes on.
	RealtimeConnectFailureReport = 5
	realtimeDedupeSize           = 1000
	// The server drops client frames past ready.limits.maxMessagesPerSecond
	// (10 when ready carries none): sends are queued to stay under it.
	realtimeDefaultMessagesPerSecond = 10
	realtimePacingMargin             = 50 * time.Millisecond
)

// RealtimeStatus is the connection state.
type RealtimeStatus string

const (
	RealtimeIdle         RealtimeStatus = "idle"
	RealtimeConnecting   RealtimeStatus = "connecting"
	RealtimeOpen         RealtimeStatus = "open"
	RealtimeReconnecting RealtimeStatus = "reconnecting"
	RealtimeClosed       RealtimeStatus = "closed"
	// RealtimeFailed follows a close that is not retried (the TS client calls
	// this "error").
	RealtimeFailed RealtimeStatus = "error"
)

// RealtimeError is a failure reported by the realtime client: a fatal close,
// a server error frame or a handler panic.
type RealtimeError struct {
	Message        string
	Code           string
	SubscriptionID string
}

func (e *RealtimeError) Error() string { return "finatic realtime: " + e.Message }

// SubscribeOptions filters one Subscribe call. Nil/empty means all.
type SubscribeOptions struct {
	// Events are the event types to receive (sent as eventTypes).
	Events []string
	// Accounts are granted account ids (sent as accountIds).
	Accounts []string
}

// RealtimeMessage is one delivered event and its place in the stream.
type RealtimeMessage struct {
	Sequence       int64
	SubscriptionID string
	// Event is the webhook body for the event. When the frame lacks fields the
	// webhook schema requires, the fields that are present are still filled in.
	Event FDXWebhookPayload
	// Raw is the event object exactly as the server sent it.
	Raw json.RawMessage
}

// RealtimeHandler is called for each event, deduplicated per subscription by
// event id. A panic is recovered and reported to OnError.
type RealtimeHandler func(RealtimeMessage)

// RealtimeResumeGap means the server could not replay everything since the
// last processed sequence: reload state through the REST API.
type RealtimeResumeGap struct {
	Action       string
	FromSequence int64
	// EarliestSequence is 0 when the server buffers nothing; check
	// EarliestSequenceNull to tell that from a real 0.
	EarliestSequence int64
	// EarliestSequenceNull is true when the frame carried earliestSequence
	// null (nothing buffered).
	EarliestSequenceNull bool
	LatestSequence       int64
}

// RealtimeTicket is a one-time WebSocket ticket.
type RealtimeTicket struct {
	Ticket string
	URL    string
}

// CloseError is returned by RealtimeSocket.Read when the peer closed the
// connection with a close frame.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string { return fmt.Sprintf("websocket closed: %d %s", e.Code, e.Reason) }

// RealtimeSocket is the WebSocket surface the client uses. Read blocks for the
// next text message and returns *CloseError for a close frame (any other error
// is treated as an abnormal close).
type RealtimeSocket interface {
	Read(ctx context.Context) ([]byte, error)
	Write(ctx context.Context, data []byte) error
	Close(code int, reason string) error
}

// SocketDialer opens a RealtimeSocket for a ticket URL.
type SocketDialer func(ctx context.Context, url string) (RealtimeSocket, error)

// DialWebSocket is the default SocketDialer (github.com/coder/websocket).
func DialWebSocket(ctx context.Context, url string) (RealtimeSocket, error) {
	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(4 << 20)
	return &wsSocket{conn}, nil
}

type wsSocket struct{ conn *websocket.Conn }

func (s *wsSocket) Read(ctx context.Context) ([]byte, error) {
	_, data, err := s.conn.Read(ctx)
	if err != nil {
		if code := websocket.CloseStatus(err); code != -1 {
			return nil, &CloseError{Code: int(code)}
		}
		return nil, err
	}
	return data, nil
}

func (s *wsSocket) Write(ctx context.Context, data []byte) error {
	return s.conn.Write(ctx, websocket.MessageText, data)
}

func (s *wsSocket) Close(code int, reason string) error {
	return s.conn.Close(websocket.StatusCode(code), reason)
}

// RealtimeOption configures NewRealtimeClient / Client.Realtime.
type RealtimeOption func(*RealtimeClient)

// WithSocketDialer replaces the default WebSocket dialer (tests, proxies).
func WithSocketDialer(d SocketDialer) RealtimeOption { return func(r *RealtimeClient) { r.dial = d } }

// RealtimeClient keeps one shared socket: it opens with the first Subscribe
// and closes with the last unsubscribe. Get one with Client.Realtime.
type RealtimeClient struct {
	getTicket func(ctx context.Context) (RealtimeTicket, error)
	dial      SocketDialer

	// Injectable for tests.
	sleep     func(ctx context.Context, d time.Duration) error
	random    func() float64
	newTicker func(d time.Duration) (<-chan time.Time, func())

	mu        sync.Mutex
	status    RealtimeStatus
	lastErr   *RealtimeError
	subs      map[string]*realtimeSub
	order     []string
	nextID    int
	conn      RealtimeSocket
	pacer     *sendPacer
	ready     bool
	attempt   int
	lastSeq   int64
	haveSeq   bool
	seen      map[string]struct{}
	seenOrder []string
	cancel    context.CancelFunc
	statusFns map[int]func(RealtimeStatus, *RealtimeError)
	errorFns  map[int]func(*RealtimeError)
	gapFns    map[int]func(RealtimeResumeGap)
	nextFnID  int
}

type realtimeSub struct {
	id      string
	opts    SubscribeOptions
	handler RealtimeHandler
}

// NewRealtimeClient builds a client from a ticket source. getTicket runs on
// every connect. A ticket error that carries an HTTP status (an *APIError)
// of 400/401/403/404/422 is fatal; anything else backs off and retries.
func NewRealtimeClient(getTicket func(ctx context.Context) (RealtimeTicket, error), opts ...RealtimeOption) *RealtimeClient {
	r := &RealtimeClient{
		getTicket: getTicket,
		dial:      DialWebSocket,
		sleep:     sleepContext,
		random:    rand.Float64,
		newTicker: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		},
		status:    RealtimeIdle,
		subs:      map[string]*realtimeSub{},
		seen:      map[string]struct{}{},
		statusFns: map[int]func(RealtimeStatus, *RealtimeError){},
		errorFns:  map[int]func(*RealtimeError){},
		gapFns:    map[int]func(RealtimeResumeGap){},
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Realtime returns the realtime client for the current session (call
// StartSession first: the ticket route is session-scoped).
func (c *Client) Realtime(opts ...RealtimeOption) (*RealtimeClient, error) {
	if c.SessionID() == "" {
		return nil, errors.New("finatic: session not started; call StartSession first")
	}
	return NewRealtimeClient(func(ctx context.Context) (RealtimeTicket, error) {
		resp, httpResp, err := c.API.RealtimeAPI.CreateRealtimeTicket(c.Context(ctx)).Execute()
		if err != nil {
			return RealtimeTicket{}, asAPIError(err, httpResp)
		}
		if resp.Error != nil {
			return RealtimeTicket{}, envelopeError(resp.Error, resp.GetTraceId(), httpResp)
		}
		s := resp.GetSuccess()
		d := s.GetData()
		return RealtimeTicket{Ticket: d.Ticket, URL: d.Url}, nil
	}, opts...), nil
}

// Subscribe registers handler for events matching opts and opens the socket
// if it is not open. The returned function stops the subscription.
func (r *RealtimeClient) Subscribe(opts SubscribeOptions, handler RealtimeHandler) (unsubscribe func()) {
	r.mu.Lock()
	r.nextID++
	id := "s" + strconv.Itoa(r.nextID)
	sub := &realtimeSub{id: id, opts: opts, handler: handler}
	r.subs[id] = sub
	r.order = append(r.order, id)
	if r.ready {
		r.sendLocked(r.subscribeFrame(sub))
	} else if r.cancel == nil {
		r.startLocked()
	}
	r.mu.Unlock()
	return func() { r.unsubscribe(id) }
}

// Status is the current connection state.
func (r *RealtimeClient) Status() RealtimeStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// Err is the error behind the "error" status, if any.
func (r *RealtimeClient) Err() *RealtimeError {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastErr
}

// OnStatusChange registers a listener for state changes; the returned
// function removes it.
func (r *RealtimeClient) OnStatusChange(fn func(RealtimeStatus, *RealtimeError)) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextFnID++
	id := r.nextFnID
	r.statusFns[id] = fn
	return func() { r.mu.Lock(); delete(r.statusFns, id); r.mu.Unlock() }
}

// OnError registers a listener for server error frames and handler panics.
func (r *RealtimeClient) OnError(fn func(*RealtimeError)) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextFnID++
	id := r.nextFnID
	r.errorFns[id] = fn
	return func() { r.mu.Lock(); delete(r.errorFns, id); r.mu.Unlock() }
}

// OnResumeGap registers a listener for replay gaps: reload state via REST.
func (r *RealtimeClient) OnResumeGap(fn func(RealtimeResumeGap)) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextFnID++
	id := r.nextFnID
	r.gapFns[id] = fn
	return func() { r.mu.Lock(); delete(r.gapFns, id); r.mu.Unlock() }
}

// Close drops every subscription and the socket.
func (r *RealtimeClient) Close() {
	r.mu.Lock()
	r.subs = map[string]*realtimeSub{}
	r.order = nil
	statusFns, status := r.closeLocked()
	r.mu.Unlock()
	statusFns(status)
}

func (r *RealtimeClient) unsubscribe(id string) {
	r.mu.Lock()
	if _, ok := r.subs[id]; !ok {
		r.mu.Unlock()
		return
	}
	delete(r.subs, id)
	for i, v := range r.order {
		if v == id {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	if len(r.subs) == 0 {
		fire, status := r.closeLocked()
		r.mu.Unlock()
		fire(status)
		return
	}
	if r.ready {
		r.sendLocked(map[string]interface{}{"type": "unsubscribe", "subscriptionId": id})
	}
	r.mu.Unlock()
}

// closeLocked stops the connection loop and resets stream state. It returns a
// function that notifies status listeners; call it after unlocking.
func (r *RealtimeClient) closeLocked() (func(RealtimeStatus), RealtimeStatus) {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.ready = false
	r.attempt = 0
	r.haveSeq = false
	r.lastSeq = 0
	r.seen = map[string]struct{}{}
	r.seenOrder = nil
	return r.setStatusLocked(RealtimeClosed, nil), RealtimeClosed
}

// setStatusLocked records the status and returns a notifier to call after
// unlocking (listeners never run under the lock).
func (r *RealtimeClient) setStatusLocked(status RealtimeStatus, err *RealtimeError) func(RealtimeStatus) {
	r.lastErr = err
	if status == r.status && err == nil {
		return func(RealtimeStatus) {}
	}
	r.status = status
	fns := make([]func(RealtimeStatus, *RealtimeError), 0, len(r.statusFns))
	for _, fn := range r.statusFns {
		fns = append(fns, fn)
	}
	return func(s RealtimeStatus) {
		for _, fn := range fns {
			fn(s, err)
		}
	}
}

func (r *RealtimeClient) setStatus(ctx context.Context, status RealtimeStatus, err *RealtimeError) {
	r.mu.Lock()
	if ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	fire := r.setStatusLocked(status, err)
	r.mu.Unlock()
	fire(status)
}

func (r *RealtimeClient) startLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go r.run(ctx)
}

func (r *RealtimeClient) subscribeFrame(s *realtimeSub) map[string]interface{} {
	f := map[string]interface{}{"type": "subscribe", "requestId": s.id, "subscriptionId": s.id}
	if len(s.opts.Events) > 0 {
		f["eventTypes"] = s.opts.Events
	}
	if len(s.opts.Accounts) > 0 {
		f["accountIds"] = s.opts.Accounts
	}
	return f
}

// sendPacer keeps one socket under the server's per-second frame limit: every
// client frame goes through one in-order queue, and a frame is written at once
// only when the last `limit` writes are more than a second (plus a margin)
// old. Its history belongs to one socket and is dropped with it.
type sendPacer struct {
	limit    int
	sentAt   []time.Time
	outbox   [][]byte
	draining bool
	done     chan struct{}
}

// wait is how long until a frame may be written without exceeding the limit.
func (p *sendPacer) wait() time.Duration {
	if len(p.sentAt) < p.limit {
		return 0
	}
	w := time.Until(p.sentAt[len(p.sentAt)-p.limit].Add(time.Second + realtimePacingMargin))
	if w < 0 {
		return 0
	}
	return w
}

// sendLocked queues a frame. One drain goroutine per connection writes the
// queue in order without holding r.mu, so a slow socket write (up to 10 s)
// never blocks reads, pings, Subscribe or Close (COV15-11).
func (r *RealtimeClient) sendLocked(frame map[string]interface{}) {
	conn, p := r.conn, r.pacer
	if conn == nil || p == nil {
		return
	}
	data, _ := json.Marshal(frame)
	p.outbox = append(p.outbox, data)
	if !p.draining {
		p.draining = true
		go r.drain(conn, p)
	}
}

// drain writes the queued frames in order as the one-second window allows.
func (r *RealtimeClient) drain(conn RealtimeSocket, p *sendPacer) {
	for {
		r.mu.Lock()
		if r.pacer != p || len(p.outbox) == 0 {
			p.draining = false
			r.mu.Unlock()
			return
		}
		if w := p.wait(); w > 0 {
			r.mu.Unlock()
			select {
			case <-time.After(w):
			case <-p.done:
			}
			continue
		}
		data := p.outbox[0]
		p.outbox = p.outbox[1:]
		p.sentAt = append(p.sentAt, time.Now())
		if len(p.sentAt) > p.limit {
			p.sentAt = p.sentAt[len(p.sentAt)-p.limit:]
		}
		r.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = conn.Write(ctx, data)
		cancel()
	}
}

// waitFlushed waits until p has no queued frames and no write in progress,
// or until limit passes.
func (r *RealtimeClient) waitFlushed(p *sendPacer, limit time.Duration) {
	deadline := time.Now().Add(limit)
	for {
		r.mu.Lock()
		busy := p.draining || len(p.outbox) > 0
		r.mu.Unlock()
		if !busy || time.Now().After(deadline) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type outcome int

const (
	outRetry outcome = iota
	outImmediate
	outClosed
	outFatal
	outStopped
)

// run is the connection loop: connect, serve, then decide what happens next.
func (r *RealtimeClient) run(ctx context.Context) {
	for ctx.Err() == nil {
		out, rerr := r.session(ctx)
		switch out {
		case outStopped:
			return
		case outFatal:
			r.mu.Lock()
			if ctx.Err() != nil {
				r.mu.Unlock()
				return
			}
			r.cancel = nil
			r.attempt = 0
			r.ready = false
			fire := r.setStatusLocked(RealtimeFailed, rerr)
			r.mu.Unlock()
			fire(RealtimeFailed)
			return
		case outClosed:
			r.mu.Lock()
			if ctx.Err() != nil {
				r.mu.Unlock()
				return
			}
			r.cancel = nil
			fire := r.setStatusLocked(RealtimeClosed, nil)
			r.mu.Unlock()
			fire(RealtimeClosed)
			return
		}
		r.mu.Lock()
		ceiling := RealtimeBackoffMax
		if r.attempt < 7 {
			if c := RealtimeBackoffBase << r.attempt; c < ceiling {
				ceiling = c
			}
		}
		delay := time.Duration(r.random() * float64(ceiling))
		if out == outImmediate {
			delay = 0
		}
		r.attempt++
		report := rerr != nil && r.attempt == RealtimeConnectFailureReport
		r.mu.Unlock()
		if report {
			r.emitError(&RealtimeError{
				Message: fmt.Sprintf("could not connect after %d attempts (%s); still retrying", RealtimeConnectFailureReport, rerr.Message),
				Code:    "connect_failed",
			})
		}
		r.setStatus(ctx, RealtimeReconnecting, nil)
		if err := r.sleep(ctx, delay); err != nil {
			return
		}
	}
}

func ticketStatus(err error) int {
	var api *APIError
	if errors.As(err, &api) {
		return api.StatusCode
	}
	return 0
}

type item struct {
	data []byte
	err  error
}

// session runs one connection from ticket to close.
func (r *RealtimeClient) session(ctx context.Context) (outcome, *RealtimeError) {
	r.mu.Lock()
	connecting := r.attempt == 0
	r.mu.Unlock()
	if connecting {
		r.setStatus(ctx, RealtimeConnecting, nil)
	} else {
		r.setStatus(ctx, RealtimeReconnecting, nil)
	}

	ticket, err := r.getTicket(ctx)
	if ctx.Err() != nil {
		return outStopped, nil
	}
	if err != nil {
		switch ticketStatus(err) {
		case 400, 401, 403, 404, 422:
			return outFatal, &RealtimeError{Message: err.Error(), Code: strconv.Itoa(ticketStatus(err))}
		}
		return outRetry, &RealtimeError{Message: "realtime ticket request failed"}
	}
	// The ticket is sent as the first message, never in the URL, so it stays
	// out of proxy and access logs.
	conn, err := r.dial(ctx, ticket.URL)
	if ctx.Err() != nil {
		if conn != nil {
			_ = conn.Close(1000, "")
		}
		return outStopped, nil
	}
	if err != nil {
		// The dial error can carry the ticket URL, so it is not repeated.
		return outRetry, &RealtimeError{Message: "WebSocket dial failed"}
	}

	authMsg, _ := json.Marshal(map[string]string{"type": "auth", "ticket": ticket.Ticket})
	if err := conn.Write(ctx, authMsg); err != nil {
		_ = conn.Close(1000, "")
		if ctx.Err() != nil {
			return outStopped, nil
		}
		return outRetry, &RealtimeError{Message: "WebSocket auth send failed"}
	}

	// The read context is not cancelled with ctx: cancelling a read aborts
	// the socket (close code 1006). The deferred Close below ends the
	// connection with a proper 1000 close and unblocks the reader.
	connCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	pacer := &sendPacer{limit: realtimeDefaultMessagesPerSecond, done: make(chan struct{})}
	r.mu.Lock()
	r.conn = conn
	r.pacer = pacer
	r.mu.Unlock()
	defer func() {
		// Let queued frames (an unsubscribe just before Close) reach the
		// socket before it closes; bounded so a dead socket cannot hold us.
		r.waitFlushed(pacer, 2*time.Second)
		r.mu.Lock()
		if r.conn == conn {
			r.conn = nil
			r.pacer = nil
			r.ready = false
		}
		r.mu.Unlock()
		close(pacer.done)
		_ = conn.Close(1000, "")
	}()

	items := make(chan item)
	go func() {
		for {
			data, err := conn.Read(connCtx)
			select {
			case items <- item{data, err}:
			case <-connCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	var tick <-chan time.Time
	stopTick := func() {}
	defer func() { stopTick() }()
	pending := 0
	for {
		select {
		case <-ctx.Done():
			return outStopped, nil
		case <-tick:
			if pending >= RealtimeMaxMissed {
				return outRetry, nil
			}
			pending++
			r.mu.Lock()
			r.sendLocked(map[string]interface{}{"type": "ping"})
			r.mu.Unlock()
		case it := <-items:
			if it.err != nil {
				return r.closeOutcome(it.err)
			}
			var frame map[string]json.RawMessage
			if json.Unmarshal(it.data, &frame) != nil {
				continue
			}
			var typ string
			_ = json.Unmarshal(frame["type"], &typ)
			switch typ {
			case "ready":
				stopTick()
				interval := RealtimePingInterval
				var hb float64
				if json.Unmarshal(frame["heartbeatSeconds"], &hb) == nil && hb > 0 {
					interval = time.Duration(hb * float64(time.Second))
				}
				tick, stopTick = r.newTicker(interval)
				pending = 0
				r.handleReady(ctx, frame)
			case "event":
				r.handleEvent(frame)
			case "pong":
				pending = 0
			case "resume_gap":
				r.handleGap(frame)
			case "error":
				r.handleServerError(frame)
			}
		}
	}
}

func (r *RealtimeClient) closeOutcome(err error) (outcome, *RealtimeError) {
	var ce *CloseError
	code := 1006
	if errors.As(err, &ce) {
		code = ce.Code
	}
	switch code {
	case 4400:
		return outFatal, &RealtimeError{Message: "Realtime connection closed for a malformed message", Code: "4400"}
	case 4403:
		return outFatal, &RealtimeError{Message: "No granted account left; run Finatic Connect again", Code: "4403"}
	case 1000:
		return outClosed, nil
	case 4401, 4410:
		r.mu.Lock()
		first := r.attempt == 0
		r.mu.Unlock()
		if first {
			return outImmediate, nil
		}
	}
	return outRetry, nil
}

func (r *RealtimeClient) handleReady(ctx context.Context, frame map[string]json.RawMessage) {
	r.mu.Lock()
	r.ready = true
	r.attempt = 0
	if r.pacer != nil {
		r.pacer.limit = realtimeDefaultMessagesPerSecond
		var limits struct {
			Max json.RawMessage `json:"maxMessagesPerSecond"`
		}
		if json.Unmarshal(frame["limits"], &limits) == nil {
			if n, ok := parseSequence(limits.Max); ok && n > 0 {
				r.pacer.limit = int(n)
			}
		}
	}
	for _, id := range r.order {
		if s, ok := r.subs[id]; ok {
			r.sendLocked(r.subscribeFrame(s))
		}
	}
	if !r.haveSeq {
		var latest int64
		_ = json.Unmarshal(frame["latestSequence"], &latest)
		r.lastSeq, r.haveSeq = latest, true
	} else {
		r.sendLocked(map[string]interface{}{"type": "resume", "fromSequence": r.lastSeq})
	}
	r.mu.Unlock()
	r.setStatus(ctx, RealtimeOpen, nil)
}

// parseSequence reads a JSON integer >= 0 (never a boolean, string or
// fractional number).
func parseSequence(raw json.RawMessage) (int64, bool) {
	n, err := strconv.ParseInt(string(bytes.TrimSpace(raw)), 10, 64)
	return n, err == nil && n >= 0
}

func isJSONString(raw json.RawMessage) bool {
	return len(raw) > 0 && bytes.TrimSpace(raw)[0] == '"'
}

func isJSONObject(raw json.RawMessage) bool {
	return len(raw) > 0 && bytes.TrimSpace(raw)[0] == '{'
}

func (r *RealtimeClient) handleEvent(frame map[string]json.RawMessage) {
	// A malformed event is ignored whole: it never moves the position.
	seq, ok := parseSequence(frame["sequence"])
	if !ok || !isJSONString(frame["subscriptionId"]) || !isJSONObject(frame["event"]) {
		return
	}
	var subID string
	if json.Unmarshal(frame["subscriptionId"], &subID) != nil {
		return
	}
	var idOnly struct {
		EventID   string `json:"eventId"`
		EventType string `json:"eventType"`
	}
	_ = json.Unmarshal(frame["event"], &idOnly)

	r.mu.Lock()
	if seq > r.lastSeq {
		r.lastSeq = seq
	}
	sub := r.subs[subID]
	dup := sub == nil || r.isDuplicateLocked(subID, idOnly.EventID)
	r.mu.Unlock()
	if dup {
		return
	}
	// Never drop an event for a missing or oddly typed field: fall back to a
	// lenient decode (no required-field check), then to the id and type alone.
	var payload FDXWebhookPayload
	if json.Unmarshal(frame["event"], &payload) != nil {
		var lenient lenientPayload
		if json.Unmarshal(frame["event"], &lenient) == nil {
			payload = FDXWebhookPayload(lenient)
		} else {
			payload = FDXWebhookPayload{EventId: idOnly.EventID, EventType: idOnly.EventType}
		}
	}
	func() {
		defer func() {
			if p := recover(); p != nil {
				r.emitError(&RealtimeError{Message: fmt.Sprint("Realtime handler panicked: ", p), Code: "handler_error", SubscriptionID: subID})
			}
		}()
		sub.handler(RealtimeMessage{Sequence: seq, SubscriptionID: subID, Event: payload, Raw: frame["event"]})
	}()
}

// lenientPayload decodes like FDXWebhookPayload without its required-field
// check (a defined type does not inherit UnmarshalJSON).
type lenientPayload FDXWebhookPayload

// isDuplicateLocked implements at-least-once dedupe (capacity 1000).
// An event without an id is never treated as a duplicate (COV15-15).
func (r *RealtimeClient) isDuplicateLocked(subID, eventID string) bool {
	if eventID == "" {
		return false
	}
	key := subID + ":" + eventID
	if _, ok := r.seen[key]; ok {
		return true
	}
	r.seen[key] = struct{}{}
	r.seenOrder = append(r.seenOrder, key)
	if len(r.seenOrder) > realtimeDedupeSize {
		delete(r.seen, r.seenOrder[0])
		r.seenOrder = r.seenOrder[1:]
	}
	return false
}

func (r *RealtimeClient) handleGap(frame map[string]json.RawMessage) {
	gap := RealtimeResumeGap{Action: "refresh_via_rest"}
	from, okFrom := parseSequence(frame["fromSequence"])
	latest, okLatest := parseSequence(frame["latestSequence"])
	if !okFrom || !okLatest {
		return
	}
	gap.FromSequence, gap.LatestSequence = from, latest
	if string(bytes.TrimSpace(frame["earliestSequence"])) == "null" {
		gap.EarliestSequenceNull = true
	} else if earliest, ok := parseSequence(frame["earliestSequence"]); ok {
		gap.EarliestSequence = earliest
	} else {
		return
	}
	r.mu.Lock()
	if gap.LatestSequence > r.lastSeq {
		r.lastSeq = gap.LatestSequence
	}
	fns := make([]func(RealtimeResumeGap), 0, len(r.gapFns))
	for _, fn := range r.gapFns {
		fns = append(fns, fn)
	}
	r.mu.Unlock()
	for _, fn := range fns {
		fn(gap)
	}
}

func (r *RealtimeClient) handleServerError(frame map[string]json.RawMessage) {
	var code, message, requestID string
	_ = json.Unmarshal(frame["code"], &code)
	_ = json.Unmarshal(frame["message"], &message)
	_ = json.Unmarshal(frame["requestId"], &requestID)
	if message == "" {
		message = code
	}
	r.mu.Lock()
	_, rejected := r.subs[requestID]
	r.mu.Unlock()
	r.emitError(&RealtimeError{Message: message, Code: code, SubscriptionID: requestID})
	if rejected && code == "invalid_subscription" {
		// It would be rejected again on every reconnect.
		r.unsubscribe(requestID)
	}
}

func (r *RealtimeClient) emitError(e *RealtimeError) {
	r.mu.Lock()
	fns := make([]func(*RealtimeError), 0, len(r.errorFns))
	for _, fn := range r.errorFns {
		fns = append(fns, fn)
	}
	r.mu.Unlock()
	for _, fn := range fns {
		fn(e)
	}
}
