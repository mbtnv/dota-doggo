package domain

import (
	"cmp"
	"slices"
	"time"
)

// Mode is the queue used for comparisons, distinct from OpenDota's draft type.
type Mode string

const (
	Ranked Mode = "ranked"
	Normal Mode = "normal"
	Turbo  Mode = "turbo"
	Event  Mode = "event"
)

var Modes = [...]Mode{Ranked, Normal, Turbo, Event}

func (m Match) Mode() Mode {
	switch {
	case m.LobbyType == 12 || m.GameMode == 19:
		return Event
	case m.GameMode == 23:
		return Turbo
	case m.LobbyType == 7 || m.LobbyType == 5 || m.LobbyType == 6:
		return Ranked
	default:
		return Normal
	}
}

// Games is a chronological slice of player-match rows within one mode.
type Games []Match

func ByMode(matches []Match, filter Mode) map[Mode]Games {
	byMode := make(map[Mode]Games)
	for _, m := range matches {
		mode := m.Mode()
		if filter == "" || filter == mode {
			byMode[mode] = append(byMode[mode], m)
		}
	}
	for _, games := range byMode {
		slices.SortFunc(games, func(a, b Match) int {
			return cmp.Or(a.EndTime.Compare(b.EndTime), cmp.Compare(a.ID, b.ID), cmp.Compare(a.PlayerID, b.PlayerID))
		})
	}
	return byMode
}

func (g Games) ByPlayer() map[int64]Games {
	rows := make(map[int64]Games)
	for _, m := range g {
		rows[m.PlayerID] = append(rows[m.PlayerID], m)
	}
	return rows
}

type Score struct {
	Played, Wins int
}

func (s *Score) add(won bool) {
	s.Played++
	if won {
		s.Wins++
	}
}
func (s Score) Winrate() float64 {
	if s.Played == 0 {
		return 0
	}
	return 100 * float64(s.Wins) / float64(s.Played)
}

// Without compares a player's results in all other games in the same queue.
// Those games can still involve other tracked players.
func (s Score) Without(shared Score) Score {
	return Score{Played: s.Played - shared.Played, Wins: s.Wins - shared.Wins}
}

func nextStreak(previous int, won bool) int {
	if won {
		return max(0, previous) + 1
	}
	return min(0, previous) - 1
}

type Performance struct {
	Score
	Kills, Deaths, Assists int
	Solo, Party            Score
	AfterTwoLosses         Score
	TimePlayed             time.Duration
	Govnoedstvo            float64
	Streak                 int // negative for losses
}

func (g Games) Performance() Performance {
	var p Performance
	for i, m := range g {
		if i >= 2 && !g[i-1].IsWin() && !g[i-2].IsWin() &&
			m.StartTime.Sub(g[i-1].EndTime) <= sessionBreak && g[i-1].StartTime.Sub(g[i-2].EndTime) <= sessionBreak {
			p.AfterTwoLosses.add(m.IsWin())
		}
		p.add(m.IsWin())
		p.Kills += m.Kills
		p.Deaths += m.Deaths
		p.Assists += m.Assists
		p.TimePlayed += m.Duration()
		if stat, ok := (Govnoedstvo{}).Calculate(m); ok {
			p.Govnoedstvo += stat.RawValue
		}
		if m.PartySize != nil {
			switch {
			case *m.PartySize == 1:
				p.Solo.add(m.IsWin())
			case *m.PartySize > 1:
				p.Party.add(m.IsWin())
			}
		}
		p.Streak = nextStreak(p.Streak, m.IsWin())
	}
	if p.Played > 0 {
		p.Govnoedstvo /= float64(p.Played)
	}
	return p
}

type HeroStats struct {
	HeroID int
	Performance
}

func (g Games) Heroes() []HeroStats {
	byHero := map[int]Games{}
	for _, m := range g {
		byHero[m.HeroID] = append(byHero[m.HeroID], m)
	}
	var out []HeroStats
	for id, games := range byHero {
		out = append(out, HeroStats{id, games.Performance()})
	}
	slices.SortFunc(out, func(a, b HeroStats) int {
		return cmp.Or(cmp.Compare(b.Played, a.Played), cmp.Compare(b.Wins, a.Wins), cmp.Compare(a.HeroID, b.HeroID))
	})
	return out
}

const sessionBreak = 90 * time.Minute

// Sessions follows actual gaps between games, including across midnight.
// Call on the history of one player.
func (g Games) Sessions() []Games {
	var out []Games
	start := 0
	for i, m := range g {
		if i > 0 && m.StartTime.Sub(g[i-1].EndTime) > sessionBreak {
			out = append(out, g[start:i:i])
			start = i
		}
	}
	if start < len(g) {
		out = append(out, g[start:])
	}
	return out
}

type Pair struct {
	A, B              int64 // A < B
	Together, Against Score // Against counts A's wins over B
	Streak            int
	LastTogether      int64
}

// Pairs counts a game once per unordered pair, even for five-player teams.
// A shared side alone does not establish membership in a premade party.
func (g Games) Pairs() []Pair {
	pairs := make(map[[2]int64]Pair)
	byMatch := make(map[int64][]Match)
	for _, m := range g {
		for _, other := range byMatch[m.ID] {
			a, b := other, m
			if a.PlayerID > b.PlayerID {
				a, b = b, a
			}
			key := [2]int64{a.PlayerID, b.PlayerID}
			pair := pairs[key]
			pair.A, pair.B = key[0], key[1]
			if (a.PlayerSlot < 128) == (b.PlayerSlot < 128) {
				pair.Together.add(a.IsWin())
				pair.LastTogether = m.ID
				pair.Streak = nextStreak(pair.Streak, a.IsWin())
			} else {
				pair.Against.add(a.IsWin())
			}
			pairs[key] = pair
		}
		byMatch[m.ID] = append(byMatch[m.ID], m)
	}
	out := make([]Pair, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Pair) int {
		return cmp.Or(cmp.Compare(b.Together.Winrate(), a.Together.Winrate()), cmp.Compare(b.Together.Played, a.Together.Played), cmp.Compare(a.A, b.A), cmp.Compare(a.B, b.B))
	})
	return out
}
