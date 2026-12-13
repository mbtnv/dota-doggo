package domain

import (
	"slices"
	"testing"
	"time"
)

func TestModePriorityAndEventStatistics(t *testing.T) {
	for _, tc := range []struct {
		game, lobby int
		want        Mode
	}{
		{22, 7, Ranked}, {1, 0, Normal}, {23, 0, Turbo}, {23, 7, Turbo}, {19, 0, Event}, {22, 12, Event}, {23, 12, Event},
	} {
		m := Match{GameMode: tc.game, LobbyType: tc.lobby}
		if m.Mode() != tc.want || (len(CalculateStatistics(m)) == 0) != (tc.want == Event) {
			t.Fatal(tc, m.Mode(), CalculateStatistics(m))
		}
	}
}

func TestReportAwardsHaveLocalScopeAndRespectTies(t *testing.T) {
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	end := at.AddDate(0, 0, 7)
	players := []Player{{ID: 1}, {ID: 2}, {ID: 3}}
	matches := []Match{
		{ID: 1, PlayerID: 1, EndTime: at, GameMode: 23},
		{ID: 1, PlayerID: 2, EndTime: at, GameMode: 23, RadiantWin: true},
		{ID: 2, PlayerID: 1, EndTime: at, GameMode: 23},
		{ID: 3, PlayerID: 2, EndTime: at, GameMode: 23, RadiantWin: true},
		{ID: 4, PlayerID: 3, EndTime: at, GameMode: 23, RadiantWin: true},
		{ID: 5, PlayerID: 1, EndTime: at, GameMode: 19, RadiantWin: true},
		{ID: 6, PlayerID: 2, EndTime: at, LobbyType: 12, RadiantWin: true},
		{ID: 7, PlayerID: 3, EndTime: at, LobbyType: 7, RadiantWin: true},
		{ID: 8, PlayerID: 3, EndTime: at, LobbyType: 0, RadiantWin: false},
		{ID: 9, PlayerID: 1, EndTime: end, GameMode: 23},
		{ID: 10, PlayerID: 2, EndTime: at.Add(-time.Second), GameMode: 23},
	}
	for i := range 5 {
		matches = append(matches, Match{ID: int64(100 + i), PlayerID: 4, EndTime: at, GameMode: 23})
	}
	summaries := ReportSummaries(players, Week, at, end, matches, nil, true)
	if len(summaries) != 7 {
		t.Fatal(summaries)
	}
	var winners []int64
	for _, s := range summaries {
		if len(s.Awards) > 0 {
			if len(s.Awards) != 1 || s.Awards[0].Kind != TurboWarrior || s.Mode != Turbo || s.Matches != 2 {
				t.Fatal(s)
			}
			winners = append(winners, s.PlayerID)
		}
	}
	if !slices.Equal(winners, []int64{1, 2}) {
		t.Fatal(winners)
	}
	top := ModeLeaders(summaries, 1)
	if len(top) != 4 || top[2].Mode != Turbo || top[2].PlayerID != 2 || top[2].Wins != 2 {
		t.Fatal(top)
	}
	for _, s := range ReportSummaries(players[:1], Month, at, end, matches, nil, false) {
		if len(s.Awards) > 0 {
			t.Fatal("personal report claimed a group award")
		}
	}
}

func TestSoloPartyAndPairs(t *testing.T) {
	solo, party := 1, 3
	g := Games{
		{ID: 1, PlayerID: 1, PlayerSlot: 0, PartySize: &party, RadiantWin: true},
		{ID: 1, PlayerID: 2, PlayerSlot: 1, RadiantWin: true},
		{ID: 1, PlayerID: 3, PlayerSlot: 129, RadiantWin: true},
		{ID: 2, PlayerID: 1, PlayerSlot: 128, PartySize: &solo, RadiantWin: true},
		{ID: 2, PlayerID: 2, PlayerSlot: 2, RadiantWin: true},
		{ID: 3, PlayerID: 1, PlayerSlot: 129},
	}
	pairs := g.Pairs()
	if len(pairs) != 3 || pairs[0].A != 1 || pairs[0].B != 2 || pairs[0].Together != (Score{1, 1}) || pairs[0].Against != (Score{1, 0}) {
		t.Fatal(pairs)
	}
	p := g.ByPlayer()[1].Performance()
	if p.Solo != (Score{1, 0}) || p.Party != (Score{1, 1}) || p.Played != 3 || p.Streak != 1 {
		t.Fatal(p)
	}
}

func TestSessionsCrossMidnightButRespectBreaks(t *testing.T) {
	at := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	g := Games{
		{StartTime: at.Add(-time.Hour), EndTime: at},
		{StartTime: at.Add(90 * time.Minute), EndTime: at.Add(2 * time.Hour)},
		{StartTime: at.Add(211 * time.Minute), EndTime: at.Add(4 * time.Hour)},
	}
	sessions := g.Sessions()
	if len(sessions) != 2 || len(sessions[0]) != 2 || sessions[0].Performance().TimePlayed != 90*time.Minute || len(sessions[1]) != 1 {
		t.Fatal(sessions)
	}
}

func TestContextDoesNotLeakOtherModesOrFutureResults(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	games := Games{
		{ID: 2, PlayerID: 1, EndTime: at, GameMode: 23},
		{ID: 5, PlayerID: 1, EndTime: at, RadiantWin: true},
		{ID: 3, PlayerID: 1, EndTime: at, GameMode: 19},
		{ID: 1, PlayerID: 1, EndTime: at, RadiantWin: true},
		{ID: 4, PlayerID: 1, EndTime: at, RadiantWin: true},
		{ID: 6, PlayerID: 1, EndTime: at},
		{ID: 7, PlayerID: 1, EndTime: at.Add(time.Second)},
	}
	for i := range games {
		games[i].StartTime = games[i].EndTime.Add(-20 * time.Minute)
	}
	if h := HighlightFor(games[1:2], games); h.Kind != PersonalRun || h.Count != 3 {
		t.Fatal(h)
	}
	if h := HighlightFor(games[4:5], games); h.Kind != NoHighlight {
		t.Fatal(h)
	}
	if h := HighlightFor([]Match{{PlayerID: 1, GameMode: 19, Deaths: 20}}, games); h.Kind != NoHighlight {
		t.Fatal(h)
	}
}

func TestDuoRunAndNominations(t *testing.T) {
	players := []Player{{ID: 1}, {ID: 2}}
	var rows Games
	for i := range 5 {
		for _, p := range players {
			rows = append(rows, Match{ID: int64(i + 1), PlayerID: p.ID, PlayerSlot: int(p.ID), RadiantWin: true, Deaths: 3})
		}
	}
	if h := HighlightFor(rows[8:], rows); h.Kind != DuoRun || h.Count != 5 || h.PartnerID != 2 {
		t.Fatal(h)
	}
	got := rows.Awards(players)
	if len(got) != 9 || got[len(got)-1].Kind != BestDuo {
		t.Fatal(got)
	}
	if len(rows[:8].Awards(players)) != 0 {
		t.Fatal("four matches won a weekly award")
	}
}

func TestHighlightsRequireRelevantHistory(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	current := Match{PlayerID: 1, ID: 20, StartTime: now.Add(-40 * time.Minute), EndTime: now, HeroID: 1, RadiantWin: true, Kills: 12, Deaths: 1}
	var history Games
	for i := range 10 {
		m := current
		m.ID = int64(i + 1)
		m.EndTime = now.Add(time.Duration(i-10) * time.Hour)
		m.StartTime = m.EndTime.Add(-40 * time.Minute)
		m.RadiantWin = i%2 == 0
		m.Kills = i
		history = append(history, m)
	}
	expect := func(kind HighlightKind, count int) {
		t.Helper()
		got := HighlightFor([]Match{current}, history)
		if got.Kind != kind || got.Count != count {
			t.Fatal(got, kind, count)
		}
	}
	expect(KillRecord, 12)
	history[0].EndTime = now.AddDate(0, 0, -91)
	expect(LongSession, 10)
	history = history[1:]
	for i := range history {
		history[i].RadiantWin = i < 7
	}
	expect(HeroForm, 8)
	for i := range history {
		history[i].RadiantWin = false
	}
	expect(BrokenCurse, 9)
	history = nil
	current.Deaths = 0
	expect(Immortal, 40)
	current.Deaths = 17
	expect(Feeding, 17)
}

func TestAfterLossesStopsAtASessionBreak(t *testing.T) {
	start := time.Date(2026, 12, 12, 23, 0, 0, 0, time.UTC)
	var rows Games
	for i, win := range []bool{false, false, true, false, false, true} {
		at := start.Add(time.Duration(i) * time.Hour)
		if i == 5 {
			at = at.Add(3 * time.Hour)
		}
		rows = append(rows, Match{StartTime: at, EndTime: at.Add(40 * time.Minute), RadiantWin: win})
	}
	if score := rows.Performance().AfterTwoLosses; score != (Score{1, 1}) {
		t.Fatal(score)
	}
}
