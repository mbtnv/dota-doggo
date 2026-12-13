package format

import (
	"fmt"
	"strings"
	"time"

	"dota-doggo/internal/domain"
)

type Analysis struct {
	Title      string
	Players    []domain.Player
	Constants  domain.Constants
	Rank       *domain.RankSummary
	Start, End time.Time
	Zone       string
}

func (a Analysis) Parts(name string, groups map[domain.Mode]domain.Games) ([]string, error) {
	period := "Вся сохранённая история"
	if !a.Start.IsZero() {
		period = Datetime(a.Start, a.Zone) + " — " + Datetime(a.End, a.Zone)
	}
	header := "<h2>" + escape(a.Title) + "</h2><p>" + escape(period) + "</p>"
	labels := make(map[int64]string)
	for _, p := range a.Players {
		labels[p.ID] = escape(p.Label())
	}
	if name == "heroes" || name == "profile" {
		header += "<p><b>" + labels[a.Players[0].ID] + "</b>"
		if a.Rank != nil {
			header += " · " + escape(rankLine(a.Rank))
			if a.Rank.SyncPending {
				header += " · ожидает обновления"
			}
		}
		header += "</p>"
	}
	var rows []richEntry
	var columns, footer string
	for _, mode := range domain.Modes {
		games := groups[mode]
		if len(games) == 0 {
			continue
		}
		label := modeLabel(mode)
		switch name {
		case "profile":
			columns = "<th>Игры</th><th>В–П</th><th>WR</th>"
			index := 0
			for index < len(games) && games[index].EndTime.Before(a.Start) {
				index++
			}
			if index == len(games) {
				continue
			}
			current := games[index:]
			stats := current.Performance()
			details := profileText(current, stats, a.Constants)
			if index > 0 {
				then := games[:index].Performance()
				details += fmt.Sprintf("<p>Предыдущий период · %d %s · %.1f%% побед. Изменение WR %+.1f п.п.</p>", then.Played, plural(then.Played, "игра", "игры", "игр"), then.Winrate(), stats.Winrate()-then.Winrate())
			}
			rows = append(rows, richEntry{row: cells(label) + scoreCells(stats.Score), details: "<p><b>" + label + "</b></p>" + details})
		case "heroes":
			columns = "<th>Герой</th><th>Игры</th><th>В–П</th><th>WR</th><th>KDA</th>"
			for _, h := range games.Heroes() {
				rows = append(rows, richEntry{row: cells(label, escape(Hero(h.HeroID, a.Constants))) + scoreCells(h.Score) + cells(kda(h.Performance, mode))})
			}
		case "compare":
			columns = "<th>Игрок</th><th>Игры</th><th>В–П</th><th>WR</th><th>KDA</th>"
			byPlayer := games.ByPlayer()
			for i, p := range a.Players {
				stats := byPlayer[p.ID].Performance()
				row := cells(label, labels[p.ID]) + scoreCells(stats.Score) + cells(kda(stats, mode))
				detail := ""
				if stats.Played > 0 && mode != domain.Event {
					detail = fmt.Sprintf("<details><summary>%s · %s</summary>%s</details>", labels[p.ID], label, performanceText(stats))
				}
				if i == 1 {
					for _, pair := range games.Pairs() {
						wins := pair.Against.Wins
						if a.Players[0].ID != pair.A {
							wins = pair.Against.Played - wins
						}
						detail += fmt.Sprintf("<p><b>%s</b> · Вместе %s", label, scoreText(pair.Together))
						if pair.Against.Played > 0 {
							detail += fmt.Sprintf("<br>Друг против друга · %s %d–%d %s", labels[a.Players[0].ID], wins, pair.Against.Played-wins, labels[p.ID])
						}
						detail += "</p>"
					}
				}
				rows = append(rows, richEntry{row: row, details: detail})
			}
		case "duos":
			columns = "<th>Пара</th><th>Игры</th><th>В–П</th><th>WR</th>"
			footer = "<footer>От 3 матчей на одной стороне. Соперники исключены. Совпадение сторон не гарантирует общую пати.</footer>"
			scores := make(map[int64]domain.Score)
			for id, g := range games.ByPlayer() {
				scores[id] = g.Performance().Score
			}
			for _, p := range games.Pairs() {
				if p.Together.Played < 3 {
					continue
				}
				pair := labels[p.A] + " + " + labels[p.B]
				otherA, otherB := scores[p.A].Without(p.Together), scores[p.B].Without(p.Together)
				detail := ""
				if otherA.Played+otherB.Played > 0 {
					detail = fmt.Sprintf("<details><summary>%s · %s · в остальных матчах</summary><p>%s · %s<br>%s · %s</p></details>", label, pair, labels[p.A], scoreText(otherA), labels[p.B], scoreText(otherB))
				}
				rows = append(rows, richEntry{row: cells(label, pair) + scoreCells(p.Together), details: detail})
			}
		case "awards":
			columns = "<th>Награда</th><th>Игрок</th><th>За что</th>"
			for _, award := range games.Awards(a.Players) {
				player := labels[award.PlayerID]
				if award.PartnerID != 0 {
					player += " + " + labels[award.PartnerID]
				}
				rows = append(rows, richEntry{row: cells(label, awardName(award.Kind), player, awardValue(award))})
			}
		case "records":
			columns = "<th>Рекорд</th><th>Игрок</th><th>Матч</th>"
			footer = "<footer>При равенстве показан первый результат в сохранённой истории за период.</footer>"
			for _, r := range games.Records() {
				m := r.Match
				link := fmt.Sprintf(`<a href="%s">%s · %s</a>`, matchURL(m.ID), escape(Hero(m.HeroID, a.Constants)), localTime(m.EndTime, a.Zone).Format("02.01.06"))
				rows = append(rows, richEntry{row: cells(label, recordText(r), labels[m.PlayerID], link)})
			}
		case "session":
			columns = "<th>Игрок</th><th>Начало и конец</th><th>В–П</th><th>В игре</th>"
			footer = "<footer>Сессия включает матчи одного режима с перерывами до 90 минут. Границы ограничены выбранным периодом.</footer>"
			byPlayer := games.ByPlayer()
			for _, p := range a.Players {
				sessions := byPlayer[p.ID].Sessions()
				if len(sessions) == 0 {
					continue
				}
				last := sessions[len(sessions)-1]
				stats := last.Performance()
				start := localTime(last[0].StartTime, a.Zone)
				end := localTime(last[len(last)-1].EndTime, a.Zone)
				window := start.Format("02.01 15:04") + " — " + end.Format("02.01 15:04")
				rows = append(rows, richEntry{row: cells(label, labels[p.ID], window, fmt.Sprintf("%d–%d", stats.Wins, stats.Played-stats.Wins), playTime(stats.TimePlayed))})
			}
		}
	}
	return richTableParts(header, "<th>Режим</th>"+columns, rows, footer)
}

func recordText(r domain.Record) string {
	if r.Metric == domain.LongestGame {
		return fmt.Sprintf("Длительность · %d мин %02d сек", r.Value/60, r.Value%60)
	}
	metric := [...]string{
		domain.MostKills: "Убийства", domain.MostAssists: "Помощь", domain.MostDeaths: "Смерти",
		domain.MostDamage: "Урон героям", domain.MostTowerDamage: "Урон строениям", domain.MostHealing: "Лечение",
	}[r.Metric]
	return fmt.Sprintf("%s · %d", metric, r.Value)
}

func cells(values ...string) string {
	return "<td>" + strings.Join(values, "</td><td>") + "</td>"
}
func playTime(t time.Duration) string {
	return fmt.Sprintf("%d ч %02d мин", int(t/time.Hour), int(t/time.Minute)%60)
}
func kda(p domain.Performance, mode domain.Mode) string {
	if mode == domain.Event || p.Played == 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f", float64(p.Kills+p.Assists)/float64(max(1, p.Deaths)))
}
func scoreCells(s domain.Score) string {
	if s.Played == 0 {
		return cells("0", "—", "—")
	}
	return fmt.Sprintf("<td>%d</td><td>%d–%d</td><td>%.1f%%</td>", s.Played, s.Wins, s.Played-s.Wins, s.Winrate())
}
func scoreText(s domain.Score) string {
	if s.Played == 0 {
		return "нет игр"
	}
	return fmt.Sprintf("%d–%d · %.1f%%", s.Wins, s.Played-s.Wins, s.Winrate())
}

func performanceText(p domain.Performance) string {
	n := float64(p.Played)
	return fmt.Sprintf("<p>В среднем K / D / A · %.1f / %.1f / %.1f<br>Среднее Govnoedstvo · %.1f%%</p>", float64(p.Kills)/n, float64(p.Deaths)/n, float64(p.Assists)/n, p.Govnoedstvo)
}

func profileText(g domain.Games, p domain.Performance, c domain.Constants) string {
	var b strings.Builder
	recent := g[max(0, len(g)-10):]
	fmt.Fprintf(&b, "<p>Форма за %d %s · ", len(recent), plural(len(recent), "игру", "игры", "игр"))
	for _, m := range recent {
		if m.IsWin() {
			b.WriteString("🟢")
		} else {
			b.WriteString("🔴")
		}
	}
	if p.Streak > 0 {
		fmt.Fprintf(&b, "<br>Подряд побед — %d", p.Streak)
	} else {
		fmt.Fprintf(&b, "<br>Подряд поражений — %d", -p.Streak)
	}
	fmt.Fprintf(&b, " · В игре %s</p>", playTime(p.TimePlayed))
	if g[0].Mode() != domain.Event {
		fmt.Fprintf(&b, "<p>KDA %s</p>%s", kda(p, g[0].Mode()), performanceText(p))
	}
	if p.Solo.Played+p.Party.Played > 0 {
		fmt.Fprintf(&b, "<p>Соло %s · Пати %s", scoreText(p.Solo), scoreText(p.Party))
		if unknown := p.Played - p.Solo.Played - p.Party.Played; unknown > 0 {
			fmt.Fprintf(&b, " · Без данных о пати — %d", unknown)
		}
		b.WriteString("</p>")
	}
	if p.AfterTwoLosses.Played >= 3 && g[0].Mode() != domain.Event {
		fmt.Fprintf(&b, "<p>После двух поражений подряд в одной сессии · %s</p>", scoreText(p.AfterTwoLosses))
	}
	heroes := g.Heroes()
	var top []string
	for _, h := range heroes[:min(3, len(heroes))] {
		top = append(top, fmt.Sprintf("%s ×%d", escape(Hero(h.HeroID, c)), h.Played))
	}
	b.WriteString("<p>" + strings.Join(top, ", ") + "</p>")
	return b.String()
}
