package format

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"dota-doggo/internal/domain"
)

func PollDuration(d time.Duration) string {
	switch {
	case d > 0 && d%time.Minute == 0:
		return fmt.Sprintf("%d мин", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%d с", d/time.Second)
	default:
		return d.String()
	}
}

func StatusParts(topic domain.Topic, players []domain.Player, overview domain.MatchesOverview, state domain.RuntimeStatus, reports []domain.ReportRun, now time.Time, interval time.Duration) ([]string, error) {
	stamp := func(at *time.Time) string {
		if at == nil {
			return "ещё не было"
		}
		return Datetime(*at, topic.Timezone)
	}
	inFlight := state.StartedAt != nil && (state.FinishedAt == nil || state.FinishedAt.Before(*state.StartedAt))
	sinceResume := state.ResumedAt != nil && (state.StartedAt == nil || state.StartedAt.Before(*state.ResumedAt))
	schedule := "Следующий опрос: первый цикл worker"
	switch {
	case topic.Paused:
		schedule = "Опрос: приостановлен · Следующий опрос: на паузе"
	case !state.WatchSince.After(domain.PollCutoff(now, interval)):
		schedule = "⚠️ Опросы задерживаются · Три интервала без успешного опроса"
	case sinceResume:
		schedule = "Ожидается первый опрос после возобновления"
	case inFlight:
		schedule = "Опрос выполняется"
	case state.FinishedAt != nil:
		schedule = "Следующий опрос: не раньше " + Datetime(state.FinishedAt.Add(interval), topic.Timezone)
	}
	var header strings.Builder
	header.WriteString("<h2>⚙️ Состояние бота</h2><p><b>" + schedule + "</b></p><p>Успешный опрос: " + stamp(state.SucceededAt) + "</p>")
	var errorParts []string
	if state.Error != nil {
		message := escape(*state.Error)
		if len([]rune(*state.Error)) <= 1024 {
			header.WriteString("<p>Ошибка: " + message + "</p>")
		} else {
			header.WriteString("<p>Полный текст ошибки — после карточки.</p>")
			var err error
			errorParts, err = TextParts("Ошибка опроса", message)
			if err != nil {
				return nil, err
			}
		}
	}
	fmt.Fprintf(&header, "<p>Игроков: %d · Записей: %d · Уникальных матчей: %d<br>Последний матч: %s</p>", len(players), overview.TotalRows, overview.UniqueMatches, stamp(overview.LastEnd))
	header.WriteString("<details><summary>Тема и расписание</summary>")
	thread := "основной чат"
	if topic.ThreadID != nil {
		thread = strconv.FormatInt(*topic.ThreadID, 10)
	}
	fmt.Fprintf(&header, "<p>Чат: %d · Тема: %s<br>Часовой пояс: %s</p>", topic.ChatID, thread, escape(topic.Timezone))
	if topic.Title != nil {
		header.WriteString("<p>Название: " + escape(*topic.Title) + "</p>")
	}
	header.WriteString("<p>Создан: " + stamp(&topic.CreatedAt))
	if !topic.Paused {
		header.WriteString("<br>Опрос: включён")
	}
	header.WriteString("<br>Интервал опроса: " + PollDuration(interval) + "</p>")
	header.WriteString("<p>Опрос начат: " + stamp(state.StartedAt) + "<br>Опрос завершён: " + stamp(state.FinishedAt))
	if state.StartedAt != nil && state.FinishedAt != nil && !inFlight {
		header.WriteString("<br>Длительность опроса: " + PollDuration(state.FinishedAt.Sub(*state.StartedAt).Round(time.Second)))
	}
	header.WriteString("</p></details>")
	var footer strings.Builder
	footer.WriteString("<details><summary>Отчёты и периоды</summary>")
	for _, r := range reports {
		fmt.Fprintf(&footer, "<p>Отчёт %s (%s): %s<br>%s — %s</p>", escape(r.Period), escape(r.Trigger), stamp(&r.CreatedAt), stamp(&r.Start), stamp(&r.End))
	}
	for _, period := range []domain.Period{domain.Day, domain.Week, domain.Month} {
		start, end, err := period.Bounds(now, topic.Timezone, true)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&footer, "<p>Период автоотчёта %s: %s — %s</p>", period, stamp(&start), stamp(&end))
	}
	footer.WriteString("</details>")
	if len(players) == 0 {
		part, err := EncodeRichPart(header.String() + footer.String())
		if err != nil {
			return nil, err
		}
		return append([]string{part}, errorParts...), nil
	}
	pages, err := paginateRich(players, 20, func(page []domain.Player) string {
		var b strings.Builder
		b.WriteString(header.String())
		b.WriteString("<details><summary>История игроков</summary><table striped compact><tr><th>Игрок</th><th>Account ID</th><th>Курсор</th></tr>")
		for _, player := range page {
			cursor := "не инициализирован"
			if player.LastSeenMatchID != nil {
				cursor = strconv.FormatInt(*player.LastSeenMatchID, 10)
			}
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%d</td><td>%s</td></tr>", escape(player.Label()), player.AccountID, cursor)
		}
		b.WriteString("</table></details>")
		b.WriteString(footer.String())
		return b.String()
	})
	if err != nil {
		return nil, err
	}
	return append(pages, errorParts...), nil
}
