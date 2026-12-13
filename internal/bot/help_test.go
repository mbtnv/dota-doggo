package bot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dota-doggo/internal/format"
	"dota-doggo/internal/telegram"
)

// A nil repository and API also check that reading help never looks up a
// player, starts a job, or performs an operation named in the query.
func readHelp(t *testing.T, text string) string {
	t.Helper()
	tg := &fakeTelegram{}
	h := Handler{Telegram: tg, Username: "doggo_bot", AdminCheck: true}
	if err := h.Handle(t.Context(), telegram.Message{Text: text, Chat: telegram.Chat{Type: "private", ID: 42}}); err != nil {
		t.Fatal(err)
	}
	if len(tg.parts) != 1 || tg.checks != 0 || !tg.parts[0].DetectEntities || tg.parts[0].Format != format.RichHTMLFormat {
		t.Fatalf("expected a single rich card without checking permissions, got %d parts and %d checks", len(tg.parts), tg.checks)
	}
	html := tg.parts[0].HTML
	if n, err := format.HTMLLength(html); err != nil || n > format.TelegramTextLimit {
		t.Fatalf("unexpected help length %d, error %v", n, err)
	}
	return html
}

func TestHelpCoversRegisteredCommands(t *testing.T) {
	overview := readHelp(t, "/help")
	top, _, ok := strings.Cut(overview, "<details>")
	if !ok || strings.Count(overview, "<details>") != strings.Count(overview, "</details>") {
		t.Fatal("missing or unbalanced help sections")
	}
	for _, want := range []string{"/players", "/last", "/session", "/awards"} {
		if !strings.Contains(top, want) {
			t.Errorf("missing shortcut %s", want)
		}
	}
	for name, spec := range commands {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(overview, "/"+name+" ") && !strings.Contains(overview, "/"+name+"</code>") {
				t.Fatal("command missing in overview")
			}
			html := readHelp(t, "/help "+name)
			if !strings.Contains(html, "<h2><code>/"+name+"</code></h2>") || strings.Contains(html, "<details>") {
				t.Fatal(html)
			}
			if hasAdminNote := strings.Contains(html, "Для администраторов"); hasAdminNote != (spec.access == management) {
				t.Fatal("wrong management hint", html)
			}
		})
	}
}

func TestHelpDetailExamplesAndFilters(t *testing.T) {
	for _, tc := range []struct {
		input  string
		want   []string
		absent string
	}{
		{"/help@doggo_bot /COMPARE@Doggo_Bot Max Sega", []string{"/compare Max Sega", "/compare mid carry | hard support", "--days=90 --mode=ranked Max Sega"}, "lastweek"},
		{"/help report", []string{"/report week", "/report yesterday Max", "lastmonth", "/report year", "lastyear", "--mode=event"}, "--days"},
		{"/help profile", []string{"/profile Max", "--days=60 --mode=ranked", "/players"}, "lastweek"},
		{"/help filters", []string{"--mode=ranked", "--mode=normal", "--mode=turbo", "--mode=event", "yesterday", "lastweek", "lastmonth", "year", "lastyear", "--days=30"}, "/untrack"},
		{"/help awards", []string{"Турбовоин", "/awards month --mode=turbo", "--days=30"}, "/untrack"},
		{"/help /untrack Max", []string{"Убрать игрока", "Для администраторов"}, "/pause"},
		{"/help resync", []string{"/resync 7 123456789", "365"}, "--days"},
		{"/help <b>bad</b>", []string{"Не нашёл", "/help profile", "/players"}, "bad"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			html := readHelp(t, tc.input)
			for _, want := range tc.want {
				if !strings.Contains(html, want) {
					t.Errorf("missing %q in %s", want, html)
				}
			}
			if strings.Contains(html, tc.absent) {
				t.Errorf("unexpected %q in %s", tc.absent, html)
			}
		})
	}
}

func TestHelpRichMessageInTopic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			ChatID   int64 `json:"chat_id"`
			ThreadID int64 `json:"message_thread_id"`
			Rich     struct {
				HTML string `json:"html"`
				Skip bool   `json:"skip_entity_detection"`
			} `json:"rich_message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if !strings.HasSuffix(r.URL.Path, "/sendRichMessage") || payload.ChatID != -1 || payload.ThreadID != 17 || payload.Rich.Skip {
			t.Errorf("wrong method, routing or entity detection: %s %+v", r.URL.Path, payload)
		}
		for _, want := range []string{"<details><summary>", "<code>/profile Max</code>", "<code>/pause</code>", "Проверка прав администратора отключена"} {
			if !strings.Contains(payload.Rich.HTML, want) {
				t.Errorf("missing %q", want)
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":123}}`))
	}))
	defer server.Close()
	client, err := telegram.New(telegram.Options{Token: "123:test", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	h := Handler{Telegram: client, Username: "doggo_bot"}
	if err := h.Handle(t.Context(), telegram.Message{Text: "/help@doggo_bot", Chat: telegram.Chat{Type: "supergroup", ID: -1}, ThreadID: ref(int64(17))}); err != nil {
		t.Fatal(err)
	}
}
