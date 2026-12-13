package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
)

func richSnapshot(t *testing.T, html string) string {
	t.Helper()
	b, err := json.Marshal(format.MessagePart{Format: format.RichHTMLFormat, HTML: html})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRichReportsUseTelegramRichPayloadAndRetryOnlyFailedPart(t *testing.T) {
	var methods, contents []string
	var waits []time.Duration
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			ChatID   int64  `json:"chat_id"`
			ThreadID int64  `json:"message_thread_id"`
			Text     string `json:"text"`
			Rich     struct {
				HTML string `json:"html"`
				Skip bool   `json:"skip_entity_detection"`
			} `json:"rich_message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		if p.ChatID != -100 || p.ThreadID != 42 || p.Text != "" || !p.Rich.Skip {
			t.Errorf("payload %+v", p)
		}
		methods = append(methods, r.URL.Path)
		contents = append(contents, p.Rich.HTML)
		if len(contents) == 2 {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"ok":false,"error_code":429,"parameters":{"retry_after":3}}`)
			return
		}
		reply(w, Message{ID: int64(len(contents))})
	}, Options{Wait: func(ctx context.Context, d time.Duration) error {
		if d > 0 {
			waits = append(waits, d)
		}
		return ctx.Err()
	}})
	thread := int64(42)
	one, two := "<h2>Report</h2><table><tr><th>Игрок</th></tr><tr><td>🐕</td></tr></table>", "<details><summary>Второй</summary><p>2–1</p></details>"
	ids, err := c.SendMessageParts(context.Background(), domain.Topic{ChatID: -100, ThreadID: &thread}, []string{richSnapshot(t, one), richSnapshot(t, two)})
	if err != nil || !reflect.DeepEqual(ids, []int64{1, 3}) || !reflect.DeepEqual(contents, []string{one, two, two}) || !reflect.DeepEqual(waits, []time.Duration{3 * time.Second}) {
		t.Fatal(ids, contents, waits, err)
	}
	for _, method := range methods {
		if method != "/bot123:test-secret/sendRichMessage" {
			t.Fatal("wrong Telegram method", method)
		}
	}
}

func TestReportBatchValidationMakesNoPartialSends(t *testing.T) {
	calls := 0
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		reply(w, Message{ID: 1})
	}, Options{})
	for _, bad := range []string{`{"format":"unknown","html":"x"}`, richSnapshot(t, "<table><tr><td>broken</table>"), richSnapshot(t, "<p>"+strings.Repeat("x", format.TelegramRichTextLimit+1)+"</p>"), "<b>unclosed", ""} {
		if _, err := c.SendMessageParts(context.Background(), domain.Topic{}, []string{richSnapshot(t, "<h2>Valid</h2>"), bad}); err == nil {
			t.Fatal("bad batch accepted", bad)
		}
	}
	if calls != 0 {
		t.Fatal("invalid batch made requests", calls)
	}
}

func TestRichCommandHintsKeepAutomaticCommandDetection(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot123:test-secret/sendRichMessage" {
			t.Error(r.URL.Path)
		}
		var p struct {
			Rich struct {
				Skip bool   `json:"skip_entity_detection"`
				HTML string `json:"html"`
			} `json:"rich_message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		if p.Rich.Skip || !strings.Contains(p.Rich.HTML, "/resync") {
			t.Errorf("command detection disabled: %+v", p)
		}
		reply(w, Message{ID: 1})
	}, Options{})
	parts, err := format.TextParts("Справка", "Историю можно загрузить через /resync.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendMessageParts(context.Background(), domain.Topic{ChatID: -100}, parts); err != nil {
		t.Fatal(err)
	}
}

func TestReportSnapshotsKeepLegacyTransportAndReturnPartialProgress(t *testing.T) {
	var methods []string
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.URL.Path)
		if len(methods) == 2 {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"forbidden"}`)
			return
		}
		reply(w, Message{ID: 10})
	}, Options{})
	ids, err := c.SendMessageParts(context.Background(), domain.Topic{}, []string{"<b>Legacy daily report</b>", richSnapshot(t, "<h2>New report</h2>"), "never sent"})
	if err == nil || !reflect.DeepEqual(ids, []int64{10}) || !reflect.DeepEqual(methods, []string{"/bot123:test-secret/sendMessage", "/bot123:test-secret/sendRichMessage"}) {
		t.Fatal(ids, methods, err)
	}
}

func TestSendDoesNotRepeatOnAmbiguousFailure(t *testing.T) {
	for _, tc := range []string{"lost response", "truncated response", "gateway failure"} {
		t.Run(tc, func(t *testing.T) {
			var calls atomic.Int32
			c := client(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch tc {
				case "lost response":
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
				case "truncated response":
					w.Header().Set("Content-Length", "100")
					fmt.Fprint(w, `{"ok":true`)
				case "gateway failure":
					w.WriteHeader(http.StatusBadGateway)
				}
			}, Options{Wait: func(context.Context, time.Duration) error { return nil }})
			_, err := c.SendMessageParts(t.Context(), domain.Topic{ChatID: -1}, []string{richSnapshot(t, "<p>answer</p>")})
			if err == nil || calls.Load() != 1 {
				t.Fatalf("server received %d copies, err=%v", calls.Load(), err)
			}
		})
	}
}

func TestSendCanRetryBeforeConnecting(t *testing.T) {
	attempts := 0
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		attempts++
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})}
	c, err := New(Options{Token: "123:test", HTTPClient: hc, MaxAttempts: 2, Wait: func(context.Context, time.Duration) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.SendMessageParts(t.Context(), domain.Topic{}, []string{richSnapshot(t, "<p>answer</p>")})
	if err == nil || attempts != 2 {
		t.Fatal(err, attempts)
	}
}
