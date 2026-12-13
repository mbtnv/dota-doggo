package domain

import "time"

type HighlightKind int

const (
	NoHighlight HighlightKind = iota
	DuoRun
	BrokenCurse
	PersonalRun
	KillRecord
	HeroForm
	Immortal
	Feeding
	LongSession
)

type Highlight struct {
	Kind                HighlightKind
	PlayerID, PartnerID int64
	Count, Previous     int
	HeroID              int
}

// HighlightFor picks one fact for the whole notification. A batch may have
// already stored newer games. Do not let them leak into an earlier card.
func HighlightFor(current, history []Match) Highlight {
	if len(current) == 0 || current[0].Mode() == Event {
		return Highlight{}
	}
	target := current[0]
	var before []Match
	for _, m := range history {
		if m.ID == target.ID || m.Mode() != target.Mode() || m.EndTime.Before(target.EndTime.AddDate(0, 0, -90)) {
			continue
		}
		if m.EndTime.Before(target.EndTime) || (m.EndTime.Equal(target.EndTime) && m.ID < target.ID) {
			before = append(before, m)
		}
	}
	g := ByMode(append(before, current...), target.Mode())[target.Mode()]
	if len(current) > 1 {
		for _, p := range g.Pairs() {
			if p.LastTogether == target.ID && milestone(p.Streak) {
				return Highlight{Kind: DuoRun, PlayerID: p.A, PartnerID: p.B, Count: p.Streak}
			}
		}
	}
	var best Highlight
	pick := func(h Highlight) {
		if best.Kind == NoHighlight || h.Kind < best.Kind {
			best = h
		}
	}
	byPlayer := g.ByPlayer()
	for _, m := range current {
		rows := byPlayer[m.PlayerID]
		if len(rows) == 0 || rows[len(rows)-1].ID != target.ID {
			continue
		}
		prior := rows[:len(rows)-1]
		previous := prior.Performance()
		h := Highlight{PlayerID: m.PlayerID, HeroID: m.HeroID}
		if m.IsWin() && previous.Streak <= -4 {
			h.Kind, h.Count = BrokenCurse, -previous.Streak
			pick(h)
		}
		if streak := nextStreak(previous.Streak, m.IsWin()); milestone(streak) {
			h.Kind, h.Count = PersonalRun, streak
			pick(h)
		}
		high := 0
		var hero Games
		for _, old := range prior {
			high = max(high, old.Kills)
			if old.HeroID == m.HeroID {
				hero = append(hero, old)
			}
		}
		if len(prior) >= 10 && m.Kills > high {
			h.Kind, h.Count, h.Previous = KillRecord, m.Kills, high
			pick(h)
		}
		if len(hero) >= 9 {
			score := append(hero[len(hero)-9:], m).Performance()
			// Only call out a newly crossed threshold, not every game
			// on a hero while a strong (or awful) streak continues.
			newWindow := len(hero) == 9 || (hero[len(hero)-10].IsWin() != m.IsWin() && (score.Wins == 8 || score.Wins == 2))
			if newWindow && ((m.IsWin() && score.Wins >= 8) || (!m.IsWin() && score.Wins <= 2)) {
				h.Kind, h.Count = HeroForm, score.Wins
				pick(h)
			}
		}
		if m.IsWin() && m.Deaths == 0 && m.Duration() >= 30*time.Minute {
			h.Kind, h.Count = Immortal, int(m.Duration()/time.Minute)
			pick(h)
		}
		if m.Deaths >= 15 {
			h.Kind, h.Count = Feeding, m.Deaths
			pick(h)
		}
		sessions := rows.Sessions()
		if n := len(sessions[len(sessions)-1]); n == 5 || n == 10 {
			h.Kind, h.Count = LongSession, n
			pick(h)
		}
	}
	return best
}

func milestone(streak int) bool {
	if streak < 0 {
		streak = -streak
	}
	return streak == 3 || (streak >= 5 && streak%5 == 0)
}
