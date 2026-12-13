//go:build integration

package bot

import (
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/store/postgres"
	"dota-doggo/internal/telegram"
	"dota-doggo/internal/testdb"
)

func TestAnalyticsAcrossModesAndCommands(t *testing.T) {
	ctx, _, pool := testdb.Open(t, true)
	repo := postgres.New(pool)
	tg := &fakeTelegram{}
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	h := Handler{Repo: repo, Telegram: tg, Now: func() time.Time { return now }, DefaultTimezone: "Europe/Moscow"}
	message := telegram.Message{Chat: telegram.Chat{ID: -555, Type: "supergroup"}, ThreadID: ref(int64(11))}
	topic, err := repo.EnsureTopic(ctx, message.Chat.ID, message.ThreadID, nil, h.DefaultTimezone)
	if err != nil {
		t.Fatal(err)
	}
	var players []int64
	for i, name := range []string{"Max <carry>", "Sega & Fox", "Outside"} {
		id, err := repo.UpsertPlayer(ctx, int64(123+i), name, nil)
		if err != nil {
			t.Fatal(err)
		}
		players = append(players, id)
		if i < 2 {
			if _, err := repo.AddPlayer(ctx, topic.ID, id, &name, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	var rows []domain.Match
	add := func(id int64, player, slot, mode, lobby int, win bool, end time.Time) {
		rows = append(rows, domain.Match{ID: id, PlayerID: players[player], PlayerSlot: slot, GameMode: mode, LobbyType: lobby, RadiantWin: win, HeroID: 74, Kills: int(id), Assists: 1, Deaths: 2, StartTime: end.Add(-time.Hour), EndTime: end})
	}
	for i := range 4 {
		end := now.Add(time.Duration(i-5) * time.Hour)
		add(int64(i+1), 0, 1, 22, 7, true, end)
		slot := 2
		if i == 3 {
			slot = 128
		}
		add(int64(i+1), 1, slot, 22, 7, true, end)
	}
	add(5, 0, 0, 23, 0, false, now.Add(-time.Hour))
	add(6, 0, 0, 23, 0, false, now.Add(-25*time.Hour))
	add(7, 1, 1, 23, 0, true, now.Add(-time.Hour))
	add(8, 1, 1, 22, 12, true, now.Add(-2*time.Hour))
	add(9, 1, 1, 19, 0, false, now.Add(-26*time.Hour))
	add(10, 0, 0, 22, 7, false, now.AddDate(0, 0, -40))
	// Midnight in Moscow is still the previous year in UTC.
	first := time.Date(2025, 12, 31, 21, 0, 0, 0, time.UTC)
	add(11, 0, 0, 23, 0, false, first)
	add(12, 1, 1, 23, 0, true, first.Add(-time.Second))
	for i := range 6 {
		add(int64(50+i), 2, 3, 23, 0, false, now.Add(-time.Hour))
	}
	rows[0].PartySize = ref(1)
	rows[2].PartySize = ref(2)
	if _, err := repo.SaveMatches(ctx, rows); err != nil {
		t.Fatal(err)
	}
	command := func(text string, wants ...string) string {
		t.Helper()
		before := len(tg.messages)
		message.Text = text
		if err := h.Handle(ctx, message); err != nil {
			t.Fatal(text, err)
		}
		html := strings.Join(tg.messages[before:], "")
		for _, want := range wants {
			if !strings.Contains(html, want) {
				t.Fatalf("%s missing %q in %s", text, want, html)
			}
		}
		if strings.Contains(html, "Outside") || strings.Contains(html, "<carry>") {
			t.Fatal("untracked or unescaped name", html)
		}
		return html
	}
	command("/profile Max <carry>", "Max &lt;carry&gt;", "Соло 1–0", "Пати 1–0", "Без данных о пати — 2", "Изменение WR +100.0 п.п.", "🔴🔴")
	command("/heroes --mode=ranked 123", "Invoker", "4–0")
	command("/compare Sega & Fox | Max <carry>", "Вместе 3–0", "Sega &amp; Fox 0–1 Max &lt;carry&gt;")
	command("/compare 123 124", "Max &lt;carry&gt; 1–0 Sega &amp; Fox")
	command("/duos month", "Max &lt;carry&gt; + Sega &amp; Fox", "3–0", "в остальных матчах", "Sega &amp; Fox · 0–1")
	command("/session --mode=ranked 123", "4 ч 00 мин")
	command("/records --mode=ranked", "/matches/10", "Убийства · 10")
	command("/records year --mode=turbo", "Убийства · 11")
	command("/records lastyear --mode=turbo", "Убийства · 12")
	command("/awards year", "Турбовоин", "3 матча в Turbo")
	command("/awards lastyear", "Sega &amp; Fox", "1 матч в Turbo")
	command("/duos year", "Max &lt;carry&gt; + Sega &amp; Fox", "3–0")
	command("/profile year --mode=ranked 123", "4–1")
	command("/heroes lastyear 124", "Invoker", "1–0")
	command("/compare year --mode=ranked 123 124", "Вместе 3–0")
	command("/session lastyear 124", "1 ч 00 мин")
	command("/leaders year --mode=ranked", "Лидеры года", "4–1")
	command("/leaders lastyear", "Лидеры года", "Sega &amp; Fox")
	command("/report year --mode=turbo", "Годовой отчёт", "01.01.2026 — 31.12.2026", "3 матча в Turbo")
	command("/report lastyear 124", "Годовой отчёт", "01.01.2025 — 31.12.2025", "1–0")
	command("/awards year --days=60", "календарный период или --days")
	command("/wrapped year", "Итоги 2026 года")
	command("/wrapped lastyear", "Итоги 2025 года")
	command("/wrapped", "Итоги 2026 года", "Общих — 4", "5 матчей · 5 ч 00 мин", "Турбовоин")
	if html := command("/wrapped 2026 Max <carry>", "Max &lt;carry&gt;", "Любимый герой"); strings.Contains(html, "Sega") || strings.Contains(html, "Турбовоин") {
		t.Fatal("personal wrapped leaked group results", html)
	}
	command("/wrapped 2027", "Укажите год")
	command("/awards", "Турбовоин", "Max &lt;carry&gt;", "2 матча в Turbo")
	command("/report yesterday", "События", "Turbo", "12.12.2026")
	command("/report week", "Турбовоин", "2 матча в Turbo", "События", "Рейтинг")
	if html := command("/report week 124", "События"); strings.Contains(html, "Турбовоин") {
		t.Fatal("awards in filtered report", html)
	}
	if html := command("/leaders week --mode=turbo", "🥇 Sega &amp; Fox", "0–2"); strings.Contains(html, "События") || strings.Contains(html, "Рейтинг") {
		t.Fatal(html)
	}
	if html := command("/profile --mode=event 124", "События", "1–1"); strings.Contains(html, "Govnoedstvo") {
		t.Fatal(html)
	}
	command("/duos --mode=turbo", "Пока нет пар")
	command("/profile --days=366 123", "от 1 до 365")
	command("/compare 123 123", "двух разных")
	command("/profile Missing", "не найден")
	command("/report month --mode=broken", "Укажите один режим")
	for _, dest := range tg.destinations {
		if dest.ChatID != topic.ChatID || dest.ThreadID == nil || *dest.ThreadID != 11 {
			t.Fatal(dest)
		}
	}
}
