package finatic

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"
)

// The realtime client against the shared protocol simulator (a real WebSocket
// server). Scenarios and simulator are byte-identical copies from
// FinaticORG/.github sdk-conformance/ (spec: realtime-protocol.md). A failure
// here is a behaviour difference from the other SDKs: fix the client, never
// loosen the scenario.

const simWait = 8 * time.Second

type simScenario struct {
	ID     string `json:"id"`
	Client struct {
		Steps []map[string]json.RawMessage `json:"steps"`
	} `json:"client"`
	Expect map[string]json.RawMessage `json:"expect"`
}

func startSimulator(t *testing.T) int {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatalf("python3 is required to run the protocol simulator: %v", err)
	}
	script, _ := filepath.Abs(filepath.Join("testdata", "conformance", "realtime_sim.py"))
	cmd := exec.Command("python3", script, "--exit-on-stdin-close")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("simulator did not report a port: %v", err)
	}
	var hello struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal([]byte(line), &hello); err != nil || hello.Port == 0 {
		t.Fatalf("bad simulator hello %q: %v", line, err)
	}
	return hello.Port
}

func simHTTP(method, url string) (int, map[string]interface{}, error) {
	req, _ := http.NewRequest(method, url, nil)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body, nil
}

// isSubsequence reports whether want appears in seen in order (gaps allowed).
func isSubsequence(want, seen []string) bool {
	i := 0
	for _, s := range seen {
		if i < len(want) && s == want[i] {
			i++
		}
	}
	return i == len(want)
}

func TestRealtimeSimulator(t *testing.T) {
	var file struct {
		Scenarios []simScenario `json:"scenarios"`
	}
	loadVectors(t, "realtime-sim.json", &file)
	if len(file.Scenarios) == 0 {
		t.Fatal("no scenarios")
	}
	port := startSimulator(t)
	for _, sc := range file.Scenarios {
		sc := sc
		t.Run(sc.ID, func(t *testing.T) {
			base := fmt.Sprintf("http://127.0.0.1:%d/scenarios/%s", port, sc.ID)
			runSimScenario(t, base, sc)
		})
	}
}

func runSimScenario(t *testing.T, base string, sc simScenario) {
	report := func() map[string]interface{} {
		_, body, _ := simHTTP("GET", base+"/report")
		return body
	}
	rc := NewRealtimeClient(func(ctx context.Context) (RealtimeTicket, error) {
		status, body, err := simHTTP("POST", base+"/ticket")
		if err != nil {
			return RealtimeTicket{}, err
		}
		if status != 200 {
			return RealtimeTicket{}, &APIError{StatusCode: status, Message: fmt.Sprintf("ticket request failed (%d)", status)}
		}
		ticket, _ := body["ticket"].(string)
		u, _ := body["url"].(string)
		return RealtimeTicket{Ticket: ticket, URL: u}, nil
	})
	defer rc.Close()

	var mu sync.Mutex
	var delivered, statuses []string
	var errs []*RealtimeError
	var gaps []RealtimeResumeGap
	rc.OnStatusChange(func(s RealtimeStatus, _ *RealtimeError) {
		mu.Lock()
		statuses = append(statuses, string(s))
		mu.Unlock()
	})
	rc.OnError(func(e *RealtimeError) { mu.Lock(); errs = append(errs, e); mu.Unlock() })
	rc.OnResumeGap(func(g RealtimeResumeGap) { mu.Lock(); gaps = append(gaps, g); mu.Unlock() })
	unsubs := map[string]func(){}
	next := 0

	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(simWait)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("timed out waiting for %s (statuses %v, delivered %d, report %v)", what, statuses, len(delivered), report())
	}
	locked := func(f func() int) func() int { return func() int { mu.Lock(); defer mu.Unlock(); return f() } }

	for _, step := range sc.Client.Steps {
		for kind, raw := range step {
			switch kind {
			case "subscribe":
				var arg struct {
					Events   []string `json:"events"`
					Accounts []string `json:"accounts"`
					Count    int      `json:"count"`
				}
				_ = json.Unmarshal(raw, &arg)
				if arg.Count == 0 {
					arg.Count = 1
				}
				for i := 0; i < arg.Count; i++ {
					next++
					unsubs["s"+strconv.Itoa(next)] = rc.Subscribe(SubscribeOptions{Events: arg.Events, Accounts: arg.Accounts}, func(m RealtimeMessage) {
						mu.Lock()
						delivered = append(delivered, m.SubscriptionID+":"+m.Event.EventId)
						mu.Unlock()
					})
				}
			case "unsubscribe":
				var id string
				_ = json.Unmarshal(raw, &id)
				unsubs[id]()
			case "sleep_ms":
				var ms int
				_ = json.Unmarshal(raw, &ms)
				time.Sleep(time.Duration(ms) * time.Millisecond)
			case "await":
				var arg map[string]json.RawMessage
				_ = json.Unmarshal(raw, &arg)
				for what, v := range arg {
					var n int
					var s string
					_ = json.Unmarshal(v, &n)
					_ = json.Unmarshal(v, &s)
					switch what {
					case "status":
						until(what+"="+s, func() bool { return string(rc.Status()) == s })
					case "delivered":
						until(what, func() bool { return locked(func() int { return len(delivered) })() >= n })
					case "gaps":
						until(what, func() bool { return locked(func() int { return len(gaps) })() >= n })
					case "errors":
						until(what, func() bool { return locked(func() int { return len(errs) })() >= n })
					case "sockets_opened":
						until(what, func() bool { v, _ := report()["sockets_opened"].(float64); return int(v) >= n })
					case "sim_done":
						until(what, func() bool { d, _ := report()["done"].(bool); return d })
					default:
						t.Fatalf("unknown await %q", what)
					}
				}
			default:
				t.Fatalf("unknown client step %q", kind)
			}
		}
	}

	time.Sleep(50 * time.Millisecond)
	sim := report()
	mu.Lock()
	defer mu.Unlock()
	if v, _ := sim["violations"].([]interface{}); len(v) != 0 {
		t.Fatalf("simulator violations: %v", v)
	}
	if done, _ := sim["done"].(bool); !done {
		t.Fatalf("simulator not done: %v", sim)
	}
	for key, raw := range sc.Expect {
		switch key {
		case "delivered":
			var want []string
			_ = json.Unmarshal(raw, &want)
			if len(want) == 0 && len(delivered) == 0 {
				continue
			}
			if !reflect.DeepEqual(delivered, want) {
				t.Errorf("delivered %v, want %v", delivered, want)
			}
		case "delivered_count":
			var n int
			_ = json.Unmarshal(raw, &n)
			if len(delivered) != n {
				t.Errorf("delivered %d, want %d", len(delivered), n)
			}
		case "delivered_last":
			var want []string
			_ = json.Unmarshal(raw, &want)
			if len(delivered) < len(want) || !reflect.DeepEqual(delivered[len(delivered)-len(want):], want) {
				t.Errorf("delivered tail %v, want %v", delivered, want)
			}
		case "final_status":
			var s string
			_ = json.Unmarshal(raw, &s)
			if string(rc.Status()) != s {
				t.Errorf("final status %q, want %q", rc.Status(), s)
			}
		case "error":
			var want struct {
				Code json.Number `json:"code"`
			}
			_ = json.Unmarshal(raw, &want)
			if e := rc.Err(); e == nil || e.Code != want.Code.String() {
				t.Errorf("error %v, want code %s", e, want.Code)
			}
		case "errors":
			var want []map[string]string
			_ = json.Unmarshal(raw, &want)
			if len(errs) != len(want) {
				t.Errorf("errors %d, want %d", len(errs), len(want))
				break
			}
			for i, w := range want {
				if c, ok := w["code"]; ok && errs[i].Code != c {
					t.Errorf("error %d code %q, want %q", i, errs[i].Code, c)
				}
				if s, ok := w["subscriptionId"]; ok && errs[i].SubscriptionID != s {
					t.Errorf("error %d subscription %q, want %q", i, errs[i].SubscriptionID, s)
				}
			}
		case "gaps":
			var want []map[string]interface{}
			_ = json.Unmarshal(raw, &want)
			got := []map[string]interface{}{}
			for _, g := range gaps {
				var earliest interface{}
				if !g.EarliestSequenceNull {
					earliest = float64(g.EarliestSequence)
				}
				got = append(got, map[string]interface{}{
					"action": g.Action, "fromSequence": float64(g.FromSequence),
					"earliestSequence": earliest, "latestSequence": float64(g.LatestSequence),
				})
			}
			if len(want) == 0 && len(got) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("gaps %v, want %v", got, want)
			}
		case "statuses_in_order":
			var want []string
			_ = json.Unmarshal(raw, &want)
			if !isSubsequence(want, statuses) {
				t.Errorf("statuses %v, want subsequence %v", statuses, want)
			}
		case "max_reconnect_delay_ms":
			var ceilings []*float64
			_ = json.Unmarshal(raw, &ceilings)
			delays, _ := sim["reconnect_delays_ms"].([]interface{})
			for i, c := range ceilings {
				if i >= len(delays) {
					break
				}
				if d, _ := delays[i].(float64); c != nil && d > *c {
					t.Errorf("reconnect delay %v ms over the ceiling %v ms (%v)", d, *c, delays)
				}
			}
		case "sim":
			var want map[string]interface{}
			_ = json.Unmarshal(raw, &want)
			for k, v := range want {
				if !reflect.DeepEqual(sim[k], v) {
					t.Errorf("sim %s = %v, want %v", k, sim[k], v)
				}
			}
		default:
			t.Errorf("unknown expect key %q", key)
		}
	}
}
