package domain

import "time"

type AwardKind int

const (
	TurboWarrior AwardKind = iota
	Champion
	Feeder
	Marathon
	GoldenDog
	BestDuo
)

type Award struct {
	Kind                AwardKind
	PlayerID, PartnerID int64
	Value               float64
	Games               int
}

// Awards only compares players in the same mode. Every tied winner gets
// a badge. The Turbo trophy measures participation, including losses.
func (g Games) Awards(players []Player) []Award {
	if len(g) == 0 || g[0].Mode() == Event {
		return nil
	}
	var winners [BestDuo + 1][]Award
	add := func(a Award) {
		best := winners[a.Kind]
		if len(best) == 0 || a.Value > best[0].Value {
			winners[a.Kind] = []Award{a}
		} else if a.Value == best[0].Value {
			winners[a.Kind] = append(best, a)
		}
	}
	byPlayer := g.ByPlayer()
	for _, player := range players {
		rows := byPlayer[player.ID]
		if len(rows) == 0 {
			continue
		}
		p := rows.Performance()
		if rows[0].Mode() == Turbo {
			add(Award{Kind: TurboWarrior, PlayerID: player.ID, Value: float64(p.Played), Games: p.Played})
			continue
		}
		if p.Played >= 5 {
			if p.Wins > 0 {
				add(Award{Kind: Champion, PlayerID: player.ID, Value: p.Winrate(), Games: p.Played})
			}
			if p.Govnoedstvo > 0 {
				add(Award{Kind: GoldenDog, PlayerID: player.ID, Value: p.Govnoedstvo, Games: p.Played})
			}
			if p.Deaths > 0 {
				add(Award{Kind: Feeder, PlayerID: player.ID, Value: float64(p.Deaths), Games: p.Played})
			}
		}
		longest := 0
		for _, session := range rows.Sessions() {
			longest = max(longest, len(session))
		}
		if longest >= 5 {
			add(Award{Kind: Marathon, PlayerID: player.ID, Value: float64(longest)})
		}
	}
	if g[0].Mode() != Turbo {
		for _, p := range g.Pairs() {
			if p.Together.Played >= 5 && p.Together.Wins > 0 {
				add(Award{Kind: BestDuo, PlayerID: p.A, PartnerID: p.B, Value: p.Together.Winrate(), Games: p.Together.Played})
			}
		}
	}
	var out []Award
	for _, group := range winners {
		out = append(out, group...)
	}
	return out
}

type RecordMetric int

const (
	MostKills RecordMetric = iota
	MostAssists
	MostDeaths
	MostDamage
	MostTowerDamage
	MostHealing
	LongestGame
)

type Record struct {
	Metric RecordMetric
	Match  Match
	Value  int
}

// Records keeps the first game to set each record in the selected window.
func (g Games) Records() []Record {
	var winners [LongestGame + 1]Record
	for _, m := range g {
		values := [...]int{
			MostKills: m.Kills, MostAssists: m.Assists, MostDeaths: m.Deaths,
			MostDamage: m.HeroDamage, MostTowerDamage: m.TowerDamage, MostHealing: m.HeroHealing,
			LongestGame: int(m.Duration() / time.Second),
		}
		for i, n := range values {
			metric := RecordMetric(i)
			if m.Mode() == Event && metric != MostDeaths && metric != LongestGame {
				continue
			}
			if n > winners[i].Value {
				winners[i] = Record{metric, m, n}
			}
		}
	}
	var out []Record
	for _, best := range winners {
		if best.Value > 0 {
			out = append(out, best)
		}
	}
	return out
}
