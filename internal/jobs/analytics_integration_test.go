//go:build integration

package jobs

import (
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/opendota"
)

func TestWorkerFreezesOneHighlightAndIgnoresOtherModes(t *testing.T) {
	ctx, _, repo, api, sender, w := setup(t)
	_, playerID := track(t, ctx, repo, -1, 123, "Fox <&>", ptr(int64(99)))
	var recent []opendota.MatchData
	for id := int64(98); id <= 102; id++ {
		row := match(t, id)
		row.StartTime = ptr(*row.StartTime + id*3600)
		if id == 100 {
			row.GameMode = ptr(23)
			row.LobbyType = ptr(0)
			row.RadiantWin = ptr(false)
		}
		if id == 102 {
			row.LobbyType = ptr(12)
			row.Deaths = ptr(20)
		}
		recent = append(recent, row)
	}
	api.matches[123] = recent
	sender.failMatch = "/matches/101"
	if err := w.PollOnce(ctx); err == nil {
		t.Fatal("expected failure")
	}
	sent := sender.snapshot()
	if len(sent) != 1 || !strings.Contains(sent[0].text, "Turbo") || strings.Contains(sent[0].text, "подряд") {
		t.Fatal(sent)
	}
	// Changing the prior result after a failed send must not rewrite the prepared card.
	earlier, err := recent[0].Snapshot(playerID)
	if err != nil {
		t.Fatal(err)
	}
	earlier.RadiantWin = false
	if _, err := repo.SaveMatches(ctx, []domain.Match{earlier}); err != nil {
		t.Fatal(err)
	}
	api.matches[123] = recent[2:]
	sender.failMatch = ""
	if err := w.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	sent = sender.snapshot()
	if len(sent) != 3 || strings.Count(sent[1].text, "Fox &lt;&amp;&gt; — 3 победы подряд") != 1 || !strings.Contains(sent[2].text, "Событие") || strings.Contains(sent[2].text, "Govnoedstvo") || strings.Contains(sent[2].text, "абонемент") {
		t.Fatal(sent)
	}
}

func TestAutoAwardsTurboWarriorIsPerTopicAndPeriod(t *testing.T) {
	ctx, _, repo, _, sender, w := setup(t)
	_, a := track(t, ctx, repo, -1, 123, "Max", nil)
	_, b := track(t, ctx, repo, -1, 456, "Sega", nil)
	track(t, ctx, repo, -2, 456, "Other topic", nil)
	w.Now = func() time.Time { return time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC) }
	start, end, _ := domain.Week.Bounds(w.now(), "UTC", true)
	var matches []domain.Match
	for i, player := range []int64{a, a, b, b, b} {
		m := domain.Match{PlayerID: player, ID: int64(100 + i), GameMode: 23, EndTime: start.Add(time.Hour)}
		if i == 3 {
			m.LobbyType = 12
		}
		if i == 4 {
			m.EndTime = end
		}
		m.StartTime = m.EndTime.Add(-time.Minute)
		matches = append(matches, m)
	}
	if _, err := repo.SaveMatches(ctx, matches); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := w.ReportsOnce(ctx, domain.Week); err != nil {
			t.Fatal(err)
		}
	}
	sent := sender.snapshot()
	if len(sent) != 2 || strings.Count(sent[0].text, "Турбовоин") != 1 ||
		!strings.Contains(sent[0].text, "Max</b><br>⚡ Турбовоин · 2 матча в Turbo") ||
		!strings.Contains(sent[1].text, "Other topic</b><br>⚡ Турбовоин · 1 матч в Turbo") {
		t.Fatal(sent)
	}
}

func TestDecemberSummaryRetriesLocalYearWithoutRepeatingMonth(t *testing.T) {
	ctx, _, repo, _, sender, w := setup(t)
	topic, id := track(t, ctx, repo, -1, 123, "Max", nil)
	if err := repo.SetTimezone(ctx, topic.ID, "Europe/Moscow"); err != nil {
		t.Fatal(err)
	}
	// The first game ends at midnight on 1 January in the topic, the second is in 2027.
	boundary := time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC)
	w.Now = func() time.Time { return boundary.Add(time.Hour) }
	var matches []domain.Match
	for i, end := range []time.Time{boundary.AddDate(-1, 0, 0), boundary} {
		matches = append(matches, domain.Match{ID: int64(100 + i), PlayerID: id, GameMode: 23, EndTime: end, StartTime: end.Add(-time.Hour)})
	}
	if _, err := repo.SaveMatches(ctx, matches); err != nil {
		t.Fatal(err)
	}
	sender.failMatch = "Итоги 2026 года"
	if err := w.ReportsOnce(ctx, domain.Month); err == nil {
		t.Fatal("expected second part to fail")
	}
	sender.failMatch = ""
	for range 2 {
		if err := w.ReportsOnce(ctx, domain.Month); err != nil {
			t.Fatal(err)
		}
	}
	sent := sender.snapshot()
	if len(sent) != 2 || !strings.Contains(sent[0].text, "Месячный отчёт") || !strings.Contains(sent[1].text, "Итоги 2026 года") || !strings.Contains(sent[1].text, "Турбовоин · 1 матч в Turbo") || !strings.Contains(sent[1].text, "/matches/100") || strings.Contains(sent[1].text, "/matches/101") {
		t.Fatal(sent)
	}
}
