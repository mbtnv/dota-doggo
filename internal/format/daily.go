package format

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"dota-doggo/internal/domain"
)

// DailyReportParts retains the daily entry point while all report periods share
// the same layout and persisted message format.
func (f Formatter) DailyReportParts(summaries []domain.Summary, c domain.Constants, zone string) ([]string, error) {
	return f.ReportParts(summaries, domain.Day, c, zone)
}

func (f Formatter) ReportParts(summaries []domain.Summary, period domain.Period, c domain.Constants, zone string) ([]string, error) {
	if len(summaries) == 0 {
		return []string{}, nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	start, end := summaries[0].Start, summaries[0].End
	title := map[domain.Period]string{domain.Day: "Дневной отчёт", domain.Week: "Недельный отчёт", domain.Month: "Месячный отчёт", domain.Year: "Годовой отчёт"}[period]
	if title == "" {
		return nil, fmt.Errorf("unknown report period")
	}
	date := start.In(loc).Format("02.01.2006")
	if period != domain.Day {
		date += " — " + end.In(loc).AddDate(0, 0, -1).Format("02.01.2006")
	}
	players := map[int64]string{}
	for _, s := range summaries {
		players[s.PlayerID] = escape(s.Label)
	}
	header := fmt.Sprintf("<h2>🐾 %s</h2><p><b>%s</b> · %s</p><p>Игроков: %d · По режимам</p>", title, date, escape(zone), len(players))
	footer := fmt.Sprintf("<footer>Период: %s — %s. Матчи учитываются по времени окончания.</footer>", escape(Datetime(start, zone)), escape(Datetime(end, zone)))
	hasRanks := slices.ContainsFunc(summaries, func(s domain.Summary) bool { return s.Rank != nil })
	tableHead := "<th>Игрок</th><th>Режим</th><th>Игры</th><th>В–П</th><th>WR</th>"
	if hasRanks {
		tableHead += "<th>Ранг OpenDota</th>"
	}
	var entries []richEntry
	rankShown := map[int64]bool{}
	for _, s := range summaries {
		row := fmt.Sprintf("<td>%s</td><td>%s</td><td>%d</td><td>%d–%d</td><td>%.0f%%</td>", escape(s.Label), modeLabel(s.Mode), s.Matches, s.Wins, s.Losses, s.Winrate)
		if s.Matches == 0 {
			row = cells(escape(s.Label), "—", "0", "—", "—")
		}
		if hasRanks {
			rank := rankLine(s.Rank)
			if rankShown[s.PlayerID] {
				rank = "—"
			}
			rankShown[s.PlayerID] = true
			if s.Rank != nil && s.Rank.SyncPending {
				rank += " · ожидает обновления"
			}
			row += "<td>" + escape(rank) + "</td>"
		}
		var badges []string
		for _, a := range s.Awards {
			badge := awardName(a.Kind) + " · " + awardValue(a)
			if a.Kind == domain.BestDuo {
				badge = awardName(a.Kind) + " с " + players[a.PartnerID] + " · " + awardValue(a)
			}
			badges = append(badges, badge)
		}
		extra := ""
		if len(badges) > 0 {
			extra = "<p>" + modeLabel(s.Mode) + " · <b>" + escape(s.Label) + "</b><br>" + strings.Join(badges, "<br>") + "</p>"
		}
		entries = append(entries, richEntry{row: row, details: extra + f.summaryDetails(s, c, zone)})
	}
	return richTableParts(header, tableHead, entries, footer)
}

func (f Formatter) summaryDetails(s domain.Summary, c domain.Constants, zone string) string {
	var b strings.Builder
	var heroes []string
	for _, hero := range s.TopHeroes {
		heroes = append(heroes, fmt.Sprintf("%s ×%d", Hero(hero[0], c), hero[1]))
	}
	top := strings.Join(heroes, ", ")
	if top == "" {
		top = "нет данных"
	}
	label := escape(s.Label)
	if s.Mode != "" {
		label += " · " + modeLabel(s.Mode)
	}
	fmt.Fprintf(&b, "<details><summary>%s · подробности</summary><p><b>Матчи:</b> %d · Победы: %d · Поражения: %d · Винрейт: %.2f%%</p>", label, s.Matches, s.Wins, s.Losses, s.Winrate)
	if s.Mode != domain.Event && s.Matches > 0 {
		fmt.Fprintf(&b, "<p><b>Средние K / D / A:</b> %.1f / %.1f / %.1f</p><p><b>GPM / XPM:</b> %.0f / %.0f · <b>Урон героям:</b> %.0f</p>", s.AvgKills, s.AvgDeaths, s.AvgAssists, s.AvgGPM, s.AvgXPM, s.AvgHeroDamage)
	}
	if s.Matches > 0 {
		fmt.Fprintf(&b, "<p><b>Средняя длительность:</b> %.1f мин</p><p><b>Лучшие серии:</b> %d побед / %d поражений</p><p><b>Герои:</b> %s</p>", s.AvgDuration, s.BestStreak, s.WorstStreak, escape(top))
	}
	if s.Rank != nil && s.Rank.SyncedAt != nil {
		fmt.Fprintf(&b, "<p><b>История ранга проверена:</b> %s</p>", escape(Datetime(*s.Rank.SyncedAt, zone)))
	}
	b.WriteString("</details>")
	return b.String()
}
