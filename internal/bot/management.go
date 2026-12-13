package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
)

func (c *command) track(ctx context.Context) error {
	input, alias := first(c.args)
	id, err := AccountID(input)
	if err != nil {
		return c.reply(ctx, "Использование: /track &lt;account ID или URL /players/id&gt; [alias]")
	}
	apiCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	p, err := c.API.Profile(apiCtx, id)
	cancel()
	if err != nil {
		return err
	}
	pid, err := c.Repo.UpsertPlayer(ctx, p.AccountID, p.Name, p.URL)
	if err != nil {
		return err
	}
	var name *string
	if alias != "" {
		name = &alias
	}
	added, err := c.Repo.AddPlayer(ctx, c.topic.ID, pid, name, &c.userID)
	if err != nil {
		return err
	}
	if !added {
		return c.reply(ctx, "Игрок уже отслеживается в этом topic.")
	}
	label := p.Name
	if name != nil {
		label = *name
	}
	text := fmt.Sprintf("Добавлен: <b>%s</b> (%d). Первый опрос сохранит историю без уведомлений.", html.EscapeString(label), id)
	if p.RankTier > 0 {
		rank := format.RankName(p.RankTier)
		if p.RankTier == 80 && p.LeaderboardRank > 0 {
			rank += fmt.Sprintf(" #%d", p.LeaderboardRank)
		}
		text += "\nРанг по данным OpenDota: " + rank
	}
	return c.reply(ctx, text)
}

func (c *command) untrack(ctx context.Context, players []domain.Player) error {
	if c.args == "" {
		return c.reply(ctx, "Использование: /untrack &lt;account ID или alias&gt;")
	}
	selected, message := choose(players, c.args)
	if message != "" {
		return c.reply(ctx, message)
	}
	_, err := c.Repo.RemovePlayer(ctx, c.topic.ID, strconv.FormatInt(selected[0].AccountID, 10))
	if err != nil {
		return err
	}
	return c.reply(ctx, "Игрок удалён из этого topic. История сохранена.")
}

func (c *command) setTimezone(ctx context.Context) error {
	if _, err := time.LoadLocation(c.args); c.args == "" || err != nil {
		return c.reply(ctx, "Неизвестная таймзона. Пример: Europe/Moscow")
	}
	if err := c.Repo.SetTimezone(ctx, c.topic.ID, c.args); err != nil {
		return err
	}
	return c.reply(ctx, "Таймзона: <b>"+html.EscapeString(c.args)+"</b>")
}

func (c *command) togglePause(ctx context.Context) error {
	if err := c.Repo.SetPaused(ctx, c.topic.ID, c.name == "pause"); err != nil {
		return err
	}
	if c.name == "pause" {
		return c.reply(ctx, "Опрос topic приостановлен. Автоотчёты продолжаются.")
	}
	return c.reply(ctx, "Опрос topic возобновлён.")
}

func (c *command) resync(ctx context.Context, players []domain.Player) error {
	days, filter, message := countFilter(c.args, 7, 365)
	if message != "" {
		return c.reply(ctx, "Использование: /resync [1–365 дней] [account ID или alias]")
	}
	selected, message := choose(players, filter)
	if message != "" {
		return c.reply(ctx, message)
	}
	if len(selected) == 0 {
		return c.reply(ctx, "В этом topic пока нет игроков.")
	}
	if c.Jobs == nil || !c.Jobs.Enqueue(c.topic, selected, days) {
		return c.reply(ctx, "Задача уже выполняется для этого topic или очередь заполнена. Попробуйте позже.")
	}
	return c.reply(ctx, fmt.Sprintf("Обновление истории за %d дней поставлено в очередь. Результат появится в этом topic.", days))
}
