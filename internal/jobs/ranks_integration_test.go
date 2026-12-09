//go:build integration

package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/bot"
	"dota-doggo/internal/domain"
	"dota-doggo/internal/telegram"
)

type fakeRankHistory struct {
	calls  []int64
	points map[int64][]domain.RankPoint
	fail   map[int64]error
}

func (a *fakeRankHistory) RankHistory(_ context.Context, account int64) ([]domain.RankPoint, error) {
	a.calls = append(a.calls, account)
	return a.points[account], a.fail[account]
}

func TestRankHistoryUsesDailyAndWeeklyCadenceAcrossTopics(t *testing.T) {
	ctx, pool, repo, _, _, w := setup(t)
	_, active := track(t, ctx, repo, -1, 123, "active", nil)
	track(t, ctx, repo, -2, 123, "same account", nil)
	_, idle := track(t, ctx, repo, -1, 456, "idle", nil)
	paused, _ := track(t, ctx, repo, -3, 789, "paused", nil)
	if err := repo.SetPaused(ctx, paused.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertPlayer(ctx, 999, "untracked", nil); err != nil {
		t.Fatal(err)
	}
	initial := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	now := initial
	w.Now = func() time.Time { return now }
	points := []domain.RankPoint{{ObservedAt: now.Add(-time.Hour), Tier: 54}}
	api := &fakeRankHistory{points: map[int64][]domain.RankPoint{123: points}, fail: map[int64]error{}}
	w.Ranks = api
	ranked := domain.Match{PlayerID: active, ID: 100, LobbyType: 7, StartTime: now.Add(-time.Hour), EndTime: now}
	unranked := domain.Match{PlayerID: idle, ID: 101, StartTime: ranked.StartTime, EndTime: now}
	if _, err := repo.SaveMatches(ctx, []domain.Match{ranked, unranked}); err != nil {
		t.Fatal(err)
	}
	if err := w.Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(api.calls, []int64{123, 456}) {
		t.Fatal("first sync", api.calls)
	}

	check := func(at time.Time, want ...int64) {
		t.Helper()
		now, api.calls = at, nil
		if err := w.syncRanks(ctx, now); err != nil || !slices.Equal(api.calls, want) {
			t.Fatalf("sync at %v: got %v, want %v, error %v", at, api.calls, want, err)
		}
	}
	check(initial.Add(23 * time.Hour))
	check(initial.Add(24*time.Hour), 123)
	check(initial.Add(72 * time.Hour)) // No recent ranked match anymore.
	check(initial.Add(7*24*time.Hour), 456)
	check(initial.Add(8*24*time.Hour), 123)
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM player_rank_history WHERE player_id=$1", active).Scan(&count); err != nil || count != 1 {
		t.Fatal("repeated history was duplicated", count, err)
	}

	if err := repo.SetPaused(ctx, paused.ID, false); err != nil {
		t.Fatal(err)
	}
	check(now, 789)
}

func TestRankSyncFailureKeepsHistoryAndReportsAvailable(t *testing.T) {
	ctx, _, repo, _, sender, w := setup(t)
	_, playerID := track(t, ctx, repo, -1, 123, "active", nil)
	initial := time.Date(2026, 12, 6, 20, 0, 0, 0, time.UTC)
	now := initial
	w.Now = func() time.Time { return now }
	api := &fakeRankHistory{
		points: map[int64][]domain.RankPoint{123: {
			{ObservedAt: initial.Add(-24 * time.Hour), Tier: 54},
			{ObservedAt: initial.Add(-time.Hour), Tier: 55},
		}},
		fail: map[int64]error{},
	}
	w.Ranks = api
	if err := w.syncRanks(ctx, now); err != nil {
		t.Fatal(err)
	}
	match := domain.Match{PlayerID: playerID, ID: 100, LobbyType: 7, StartTime: initial.Add(-time.Hour), EndTime: initial}
	if _, err := repo.SaveMatches(ctx, []domain.Match{match}); err != nil {
		t.Fatal(err)
	}
	api.fail[123] = errors.New("offline")
	now = initial.Add(24 * time.Hour)
	if err := w.Cycle(ctx); err != nil {
		t.Fatal("rank failure blocked the cycle", err)
	}
	sent := sender.snapshot()
	if len(sent) != 3 || !strings.Contains(sent[0].text, "Легенда IV → Легенда V ↑") ||
		!strings.Contains(sent[0].text, "ожидает обновления") || !strings.Contains(sent[0].text, "История ранга проверена:") {
		t.Fatal("rank history missing from the daily report", sent)
	}
	now = now.Add(59 * time.Minute)
	if err := w.syncRanks(ctx, now); err != nil || len(api.calls) != 2 {
		t.Fatal("retried too early", api.calls, err)
	}
	now = now.Add(time.Minute)
	delete(api.fail, 123)
	api.points[123] = nil // An empty successful response must not erase the history.
	if err := w.syncRanks(ctx, now); err != nil || len(api.calls) != 3 {
		t.Fatal("did not retry", api.calls, err)
	}
	ranks, err := repo.RankSummaries(ctx, []int64{playerID}, initial.Add(-12*time.Hour), now)
	rank := ranks[playerID]
	if err != nil || rank.StartTier != 54 || rank.EndTier != 55 || rank.Changes != 1 || rank.SyncPending ||
		rank.SyncedAt == nil || !rank.SyncedAt.Equal(now) {
		t.Fatal("history or sync status lost", rank, err)
	}
}

func TestRankRefreshRunsBeforeLocalDailyReport(t *testing.T) {
	ctx, _, repo, _, sender, w := setup(t)
	topic, playerID := track(t, ctx, repo, -1, 123, "active", nil)
	if err := repo.SetTimezone(ctx, topic.ID, "Europe/Moscow"); err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2026, 12, 6, 21, 0, 0, 0, time.UTC)
	now := midnight.Add(-15 * time.Minute)
	w.Now = func() time.Time { return now }
	api := &fakeRankHistory{points: map[int64][]domain.RankPoint{123: {
		{ObservedAt: midnight.Add(-48 * time.Hour), Tier: 54},
	}}}
	w.Ranks = api
	if err := w.syncRanks(ctx, now); err != nil {
		t.Fatal(err)
	}
	match := domain.Match{PlayerID: playerID, ID: 100, LobbyType: 7, StartTime: now.Add(-time.Hour), EndTime: now}
	if _, err := repo.SaveMatches(ctx, []domain.Match{match}); err != nil {
		t.Fatal(err)
	}
	api.points[123] = append(api.points[123], domain.RankPoint{ObservedAt: midnight.Add(-5 * time.Minute), Tier: 55})
	now = midnight.Add(-time.Minute)
	if err := w.syncRanks(ctx, now); err != nil || len(api.calls) != 1 {
		t.Fatal("duplicate refresh before midnight", api.calls, err)
	}
	now = midnight.Add(time.Minute)
	if err := w.Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	sent := sender.snapshot()
	if len(api.calls) != 2 || len(sent) != 3 || !strings.Contains(sent[0].text, "Легенда IV → Легенда V ↑") {
		t.Fatal("daily report missed the last change before local midnight", api.calls, sent)
	}
}

func TestRankPeriodsUseLocalBoundariesAndManualCutoff(t *testing.T) {
	ctx, _, repo, api, sender, w := setup(t)
	topic, player := track(t, ctx, repo, -1, 123, "player", nil)
	const zone = "Europe/Moscow"
	if err := repo.SetTimezone(ctx, topic.ID, zone); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	december := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, loc) }
	now := december(7, 12)
	w.Now = func() time.Time { return now }
	points := []domain.RankPoint{
		{ObservedAt: december(7, 13), Tier: 75},
		{ObservedAt: time.Date(2026, 10, 31, 23, 0, 0, 0, loc), Tier: 54},
		{ObservedAt: time.Date(2026, 11, 15, 20, 0, 0, 0, loc), Tier: 55},
		{ObservedAt: december(4, 20), Tier: 61},
		{ObservedAt: december(6, 0), Tier: 62},
		{ObservedAt: december(7, 0), Tier: 63},
		{ObservedAt: december(7, 8), Tier: 62},
		{ObservedAt: now, Tier: 71},
	}
	rankAPI := &fakeRankHistory{points: map[int64][]domain.RankPoint{123: points}}
	w.Ranks = rankAPI
	if err := w.syncRanks(ctx, now); err != nil {
		t.Fatal(err)
	}
	for _, period := range []domain.Period{domain.Day, domain.Week, domain.Month} {
		if err := w.ReportsOnce(ctx, period); err != nil {
			t.Fatal(period, err)
		}
	}
	if _, err := repo.SaveMatches(ctx, []domain.Match{{PlayerID: player, ID: 100, StartTime: december(7, 9), EndTime: december(7, 10)}}); err != nil {
		t.Fatal(err)
	}
	h := bot.Handler{Repo: repo, API: api, Telegram: sender, Now: w.Now}
	for _, period := range []domain.Period{domain.Day, domain.Week, domain.Month} {
		message := telegram.Message{Text: "/report " + string(period) + " 123", Chat: telegram.Chat{ID: -1, Type: "supergroup"}, From: &telegram.User{ID: 7}}
		if err := h.Handle(ctx, message); err != nil {
			t.Fatal(period, err)
		}
	}
	if len(rankAPI.calls) != 1 {
		t.Fatal("report called OpenDota for rank history", rankAPI.calls)
	}
	want := []string{
		"Древний I → Древний II ↑",
		"Легенда V → Древний II ↑ · изменений: 2",
		"Легенда IV → Легенда V ↑",
		"Древний II → Древний II · изменений: 2",
		"Древний II → Древний II · изменений: 2",
		"Легенда V → Древний II ↑ · изменений: 4",
	}
	sent := sender.snapshot()
	if len(sent) != len(want) {
		t.Fatal("wrong number of reports", sent)
	}
	for i, text := range want {
		if !strings.Contains(sent[i].text, text) || strings.Contains(sent[i].text, "Божество") {
			t.Errorf("report %d: want %q, got %s", i, text, sent[i].text)
		}
	}
}
