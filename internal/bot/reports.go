package bot

import (
	"context"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
)

func (c command) last(ctx context.Context, players []domain.Player) error {
	count, filter, message := countFilter(c.args, 5, 10)
	if message != "" {
		return c.reply(ctx, "Использование: /last [1–10] [account ID или alias]")
	}
	selected, message := choose(players, filter)
	if message != "" {
		return c.reply(ctx, message)
	}
	matches, err := c.Repo.RecentMatches(ctx, ids(selected), ids(players), count)
	if err != nil {
		return err
	}
	if len(matches) == 0 {
		return c.reply(ctx, "Матчей пока нет. Историю можно загрузить через /resync.")
	}
	constants, err := c.Repo.Constants(ctx)
	if err != nil {
		return err
	}
	// Put the selected player first without dropping the other participants.
	ordered := players
	if filter != "" {
		ordered = append([]domain.Player{}, selected...)
		for _, p := range players {
			if p.ID != selected[0].ID {
				ordered = append(ordered, p)
			}
		}
	}
	var parts []string
	for _, group := range format.GroupMatches(ordered, matches) {
		messages, err := c.Formatter.MatchParts(group, constants, c.topic.Timezone)
		if err != nil {
			return err
		}
		parts = append(parts, messages...)
	}
	return c.send(ctx, parts)
}

func (c command) report(ctx context.Context, players []domain.Player) error {
	periodText, filter := first(c.args)
	period := domain.Period(periodText)
	if !period.Valid() || (c.name == "leaders" && filter != "") {
		return c.reply(ctx, "Укажите период: day, week или month.")
	}
	selected, message := choose(players, filter)
	if message != "" {
		return c.reply(ctx, message)
	}
	now := c.now()
	start, end, err := period.Bounds(now, c.topic.Timezone, false)
	if err != nil {
		return err
	}
	playerIDs := ids(selected)
	matches, err := c.Repo.Matches(ctx, playerIDs, start, end)
	if err != nil {
		return err
	}
	if c.name == "leaders" {
		summaries := domain.TopicSummaries(selected, period, start, end, matches, true)
		if len(summaries) == 0 {
			return c.reply(ctx, "Для выбранного периода данных нет.")
		}
		parts, err := format.LeaderParts(domain.Leaders(summaries, 10), period, c.topic.Timezone)
		if err != nil {
			return err
		}
		return c.send(ctx, parts)
	}
	ranks, err := c.Repo.RankSummaries(ctx, playerIDs, start, now)
	if err != nil {
		return err
	}
	summaries := domain.ReportSummaries(selected, period, start, end, matches, ranks)
	if len(summaries) == 0 {
		return c.reply(ctx, "Для выбранного периода данных нет.")
	}
	constants, err := c.Repo.Constants(ctx)
	if err != nil {
		return err
	}
	parts, err := c.Formatter.ReportParts(summaries, period, constants, c.topic.Timezone)
	if err != nil {
		return err
	}
	messages, err := c.Telegram.SendMessageParts(ctx, c.topic, parts)
	if err != nil {
		return err
	}
	var messageID *int64
	if len(messages) > 0 {
		messageID = &messages[len(messages)-1]
	}
	return c.Repo.RecordReport(ctx, c.topic.ID, domain.ReportRun{Period: periodText, Trigger: "manual", Start: start, End: end, MessageID: messageID})
}
