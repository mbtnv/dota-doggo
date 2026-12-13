package domain

import (
	"sort"
	"time"
)

func TopicSummaries(players []Player, period Period, start, end time.Time, matches []Match, excludeEmpty bool) []Summary {
	return topicSummaries(players, period, start, end, matches, nil, excludeEmpty, false)
}

func ReportSummaries(players []Player, period Period, start, end time.Time, matches []Match, ranks map[int64]RankSummary, group bool) []Summary {
	return topicSummaries(players, period, start, end, matches, ranks, period == Day, group && period != Day)
}

func topicSummaries(players []Player, period Period, start, end time.Time, matches []Match, ranks map[int64]RankSummary, excludeEmpty, awards bool) []Summary {
	tracked := make(map[int64]bool)
	for _, p := range players {
		tracked[p.ID] = true
	}
	var selected []Match
	for _, m := range matches {
		if tracked[m.PlayerID] && !m.EndTime.Before(start) && m.EndTime.Before(end) {
			selected = append(selected, m)
		}
	}
	groups := ByMode(selected, "")
	seen := make(map[int64]bool)
	var out []Summary
	for _, mode := range Modes {
		games := groups[mode]
		byPlayer := games.ByPlayer()
		badges := make(map[int64][]Award)
		if awards {
			for _, a := range games.Awards(players) {
				badges[a.PlayerID] = append(badges[a.PlayerID], a)
			}
		}
		for _, p := range players {
			if len(byPlayer[p.ID]) == 0 {
				continue
			}
			s := Summarize(p, period, start, end, byPlayer[p.ID])
			s.Mode, s.Awards = mode, badges[p.ID]
			if rank, ok := ranks[p.ID]; ok && !seen[p.ID] {
				s.Rank = &rank
			}
			seen[p.ID] = true
			out = append(out, s)
		}
	}
	for _, p := range players {
		rank, ok := ranks[p.ID]
		if seen[p.ID] || (excludeEmpty && rank.Changes == 0) {
			continue
		}
		s := Summarize(p, period, start, end, nil)
		if ok {
			s.Rank = &rank
		}
		out = append(out, s)
	}
	return out
}

// ModeLeaders restarts the ranking for every queue.
func ModeLeaders(summaries []Summary, limit int) []Summary {
	var out []Summary
	for _, mode := range Modes {
		var rows []Summary
		for _, s := range summaries {
			if s.Mode == mode {
				rows = append(rows, s)
			}
		}
		out = append(out, Leaders(rows, limit)...)
	}
	return out
}

func Leaders(summaries []Summary, limit int) []Summary {
	if limit < 1 {
		return nil
	}
	out := append([]Summary(nil), summaries...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Winrate != b.Winrate {
			return a.Winrate > b.Winrate
		}
		if a.Wins != b.Wins {
			return a.Wins > b.Wins
		}
		if a.Matches != b.Matches {
			return a.Matches > b.Matches
		}
		return a.PlayerID < b.PlayerID
	})
	return out[:min(limit, len(out))]
}
