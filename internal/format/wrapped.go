package format

import (
	"fmt"
	"strings"
	"time"

	"dota-doggo/internal/domain"
)

// WrappedParts counts the time of a shared game once for the topic and once
// for each participant. Personal requests omit group awards.
func (a Analysis) WrappedParts(groups map[domain.Mode]domain.Games, group bool) ([]string, error) {
	var rows []richEntry
	var overview strings.Builder
	labels := map[int64]string{}
	for _, p := range a.Players {
		labels[p.ID] = escape(p.Label())
	}
	for _, mode := range domain.Modes {
		games := groups[mode]
		if len(games) == 0 {
			continue
		}
		seen := map[int64]int{}
		var duration time.Duration
		shared := 0
		for _, m := range games {
			seen[m.ID]++
			switch seen[m.ID] {
			case 1:
				duration += m.Duration()
			case 2:
				shared++
			}
		}
		fmt.Fprintf(&overview, "<p><b>%s</b> · %d %s · %s", modeLabel(mode), len(seen), plural(len(seen), "матч", "матча", "матчей"), playTime(duration))
		if shared > 0 {
			fmt.Fprintf(&overview, " · Общих — %d", shared)
		}
		overview.WriteString("</p>")
		awards := map[int64][]string{}
		if group {
			for _, award := range games.Awards(a.Players) {
				name := awardName(award.Kind)
				if award.PartnerID != 0 {
					name += " с " + labels[award.PartnerID]
				}
				awards[award.PlayerID] = append(awards[award.PlayerID], name+" · "+awardValue(award))
			}
		}
		byPlayer := games.ByPlayer()
		for _, player := range a.Players {
			g := byPlayer[player.ID]
			if len(g) == 0 {
				continue
			}
			stats := g.Performance()
			heroes := g.Heroes()
			bestRun, run := 0, 0
			longest := g[0]
			for _, m := range g {
				if m.IsWin() {
					run++
				} else {
					run = 0
				}
				bestRun = max(bestRun, run)
				if m.Duration() > longest.Duration() {
					longest = m
				}
			}
			row := cells(modeLabel(mode), labels[player.ID], playTime(stats.TimePlayed)) + scoreCells(stats.Score)
			detail := fmt.Sprintf(`<details><summary>%s · %s · %d %s</summary><p>Любимый герой — %s ×%d<br>Самая длинная серия побед — %d<br><a href="%s">Самая долгая игра</a> · %s</p>`, labels[player.ID], modeLabel(mode), len(heroes), plural(len(heroes), "герой", "героя", "героев"), escape(Hero(heroes[0].HeroID, a.Constants)), heroes[0].Played, bestRun, matchURL(longest.ID), playTime(longest.Duration()))
			if names := awards[player.ID]; len(names) > 0 {
				detail += "<p>" + strings.Join(names, "<br>") + "</p>"
			}
			rows = append(rows, richEntry{row: row, details: detail + "</details>"})
		}
	}
	header := fmt.Sprintf("<h2>🐾 Итоги %d года</h2>", localTime(a.Start, a.Zone).Year()) + overview.String()
	footer := "<footer>По сохранённым играм. В сводке каждый матч учтён один раз. Общие матчи включают и встречи друг против друга.</footer>"
	return richTableParts(header, "<th>Режим</th><th>Игрок</th><th>В игре</th><th>Игры</th><th>В–П</th><th>WR</th>", rows, footer)
}
