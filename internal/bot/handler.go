package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
	"dota-doggo/internal/opendota"
	"dota-doggo/internal/telegram"
)

type Repository interface {
	ClaimCommand(context.Context, int64, int64, int64) (bool, error)
	EnsureTopic(context.Context, int64, *int64, *string, string) (domain.Topic, error)
	SetTimezone(context.Context, int64, string) error
	SetPaused(context.Context, int64, bool) error
	UpsertPlayer(context.Context, int64, string, *string) (int64, error)
	AddPlayer(context.Context, int64, int64, *string, *int64) (bool, error)
	RemovePlayer(context.Context, int64, string) (bool, error)
	Players(context.Context, int64) ([]domain.Player, error)
	Analytics(context.Context, []int64, time.Time, time.Time) ([]domain.Match, error)
	RankSummaries(context.Context, []int64, time.Time, time.Time) (map[int64]domain.RankSummary, error)
	RecentMatches(context.Context, []int64, []int64, int) ([]domain.Match, error)
	Overview(context.Context, []int64) (domain.MatchesOverview, error)
	Runtime(context.Context, int64) (domain.RuntimeStatus, error)
	LatestReports(context.Context, int64) ([]domain.ReportRun, error)
	RecordReport(context.Context, int64, domain.ReportRun) error
	Constants(context.Context) (domain.Constants, error)
}
type Telegram interface {
	SendMessageParts(context.Context, domain.Topic, []string) ([]int64, error)
	IsAdmin(context.Context, int64, int64) (bool, error)
}
type OpenDota interface {
	Profile(context.Context, int64) (opendota.Profile, error)
	RateLimits(context.Context, bool) (*opendota.RateLimits, error)
}
type ResyncQueue interface {
	Enqueue(domain.Topic, []domain.Player, int) bool
}
type Handler struct {
	BotID                     int64
	Repo                      Repository
	Telegram                  Telegram
	API                       OpenDota
	Jobs                      ResyncQueue
	Username, DefaultTimezone string
	AllowedUserIDs            map[int64]bool
	AdminCheck                bool
	Now                       func() time.Time
	Formatter                 format.Formatter
	PollInterval              time.Duration
}

type access int

const (
	global access = iota
	group
	management
)

// command holds the state of a single update. The handler is shared.
type command struct {
	*Handler
	topic             domain.Topic
	name, args, title string
	userID            int64
	replyStarted      bool
}

type commandFunc func(*command, context.Context) error

var commands = map[string]struct {
	title  string
	access access
	run    commandFunc
}{
	"help":         {"🐾 Справка", global, (*command).help},
	"limits":       {"📡 Лимиты OpenDota", global, (*command).limits},
	"players":      {"👥 Игроки", group, withPlayers((*command).players)},
	"status":       {"⚙️ Состояние бота", group, withPlayers((*command).status)},
	"report":       {"📊 Отчёт", group, withPlayers((*command).report)},
	"leaders":      {"🏆 Лидеры", group, withPlayers((*command).report)},
	"profile":      {"👤 Профиль", group, withPlayers((*command).analytics)},
	"heroes":       {"🦸 Герои", group, withPlayers((*command).analytics)},
	"compare":      {"⚔️ Сравнение", group, withPlayers((*command).analytics)},
	"duos":         {"🤝 Сыгранность", group, withPlayers((*command).analytics)},
	"session":      {"🌙 Последние сессии", group, withPlayers((*command).analytics)},
	"records":      {"🏆 Рекорды", group, withPlayers((*command).analytics)},
	"awards":       {"🐕 Награды", group, withPlayers((*command).analytics)},
	"wrapped":      {"🐾 Итоги года", group, withPlayers((*command).analytics)},
	"last":         {"🎮 Последние матчи", group, withPlayers((*command).last)},
	"track":        {"👤 Отслеживание игрока", management, (*command).track},
	"untrack":      {"👤 Отслеживание игрока", management, withPlayers((*command).untrack)},
	"resync":       {"🔄 Обновление истории", management, withPlayers((*command).resync)},
	"pause":        {"⏸ Управление опросом", management, (*command).togglePause},
	"resume":       {"▶️ Управление опросом", management, (*command).togglePause},
	"set_timezone": {"🕒 Часовой пояс", management, (*command).setTimezone},
}

func withPlayers(run func(*command, context.Context, []domain.Player) error) commandFunc {
	return func(c *command, ctx context.Context) error {
		players, err := c.Repo.Players(ctx, c.topic.ID)
		if err != nil {
			return err
		}
		return run(c, ctx, players)
	}
}

func (h *Handler) Handle(ctx context.Context, m telegram.Message) error {
	name, args, ok := Command(m.Text, h.Username)
	if !ok {
		return nil
	}
	spec, ok := commands[name]
	if !ok {
		return nil
	}

	// A quota wait or broken dependency must not occupy polling indefinitely.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := &command{Handler: h, name: name, args: args, title: spec.title,
		topic: domain.Topic{ChatID: m.Chat.ID, ThreadID: m.ThreadID}}
	if h.BotID > 0 && m.ID > 0 {
		claimCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		claimed, err := h.Repo.ClaimCommand(claimCtx, h.BotID, m.Chat.ID, m.ID)
		stop()
		if err != nil {
			// Help and limits remain available during a database outage.
			if spec.access == global {
				if sendErr := spec.run(c, ctx); sendErr != nil {
					return sendErr
				}
			} else if ctx.Err() == nil {
				_ = c.reply(ctx, "База данных недоступна. Повторите команду позже.")
			}
			return fmt.Errorf("claim Telegram command: %w", err)
		}
		if !claimed {
			return nil
		}
	}
	if spec.access == global {
		return spec.run(c, ctx)
	}
	if m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		return c.reply(ctx, "Команда доступна только в группе или topic.")
	}
	if spec.access == management {
		allowed, err := h.canManage(ctx, m)
		if err != nil {
			_ = c.reply(ctx, "Не удалось проверить права. Попробуйте позже.")
			return err
		}
		if !allowed {
			return c.reply(ctx, "Команда доступна только админам чата или разрешенным пользователям.")
		}
		c.userID = m.From.ID
	}
	zone := h.DefaultTimezone
	if zone == "" {
		zone = "UTC"
	}
	topic, err := h.Repo.EnsureTopic(ctx, m.Chat.ID, m.ThreadID, m.Chat.Title, zone)
	if err != nil {
		_ = c.reply(ctx, "Не удалось прочитать настройки topic. Попробуйте позже.")
		return err
	}
	c.topic = topic
	err = spec.run(c, ctx)
	// Telegram may have accepted some or all of a reply even on error.
	if err != nil && !c.replyStarted && ctx.Err() == nil {
		_ = c.reply(ctx, "Не удалось выполнить команду. Попробуйте позже.")
	}
	return err
}

func (h *Handler) canManage(ctx context.Context, m telegram.Message) (bool, error) {
	if m.From == nil || m.From.ID <= 0 {
		return false, nil
	}
	if !h.AdminCheck || h.AllowedUserIDs[m.From.ID] {
		return true, nil
	}
	return h.Telegram.IsAdmin(ctx, m.Chat.ID, m.From.ID)
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (c *command) deliver(ctx context.Context, parts []string) ([]int64, error) {
	c.replyStarted = true
	return c.Telegram.SendMessageParts(ctx, c.topic, parts)
}

func (c *command) send(ctx context.Context, parts []string) error {
	_, err := c.deliver(ctx, parts)
	return err
}

func (c *command) reply(ctx context.Context, text string) error {
	parts, err := format.TextParts(c.title, text)
	if err != nil {
		return err
	}
	return c.send(ctx, parts)
}

func (c *command) help(ctx context.Context) error {
	// A pasted command is documentation input only. Never dispatch it.
	name, _ := first(c.args)
	name = strings.TrimPrefix(strings.ToLower(name), "/")
	if base, mention, ok := strings.Cut(name, "@"); ok && strings.EqualFold(mention, c.Username) {
		name = base
	}
	parts, err := format.HelpParts(name, c.AdminCheck)
	if err != nil {
		return err
	}
	return c.send(ctx, parts)
}

func (c *command) players(ctx context.Context, players []domain.Player) error {
	if len(players) == 0 {
		return c.reply(ctx, "В этом topic пока нет игроков. Добавление: /track &lt;account ID&gt; [alias]")
	}
	parts, err := format.PlayerParts(players)
	if err != nil {
		return err
	}
	return c.send(ctx, parts)
}

func (c *command) limits(ctx context.Context) error {
	apiCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	limits, err := c.API.RateLimits(apiCtx, true)
	cancel()
	if err != nil {
		_ = c.reply(ctx, "Не удалось обновить лимиты OpenDota. Попробуйте позже.")
		return err
	}
	text := "OpenDota не передал заголовки лимитов."
	if limits != nil {
		show := func(v *int64) string {
			if v == nil {
				return "неизвестно"
			}
			return strconv.FormatInt(*v, 10)
		}
		text = fmt.Sprintf("<b>OpenDota</b>\nМинута: %s / %s\nДень: %s / %s\nПауза между запросами: %s", show(limits.RemainingMinute), show(limits.LimitMinute), show(limits.RemainingDay), show(limits.LimitDay), limits.RecommendedPause.Round(time.Second))
		if limits.ServerTime != nil {
			text += "\nВремя сервера: " + format.Datetime(*limits.ServerTime, "UTC")
		}
	}
	return c.reply(ctx, text)
}

func (c *command) status(ctx context.Context, players []domain.Player) error {
	overview, err := c.Repo.Overview(ctx, ids(players))
	if err != nil {
		return err
	}
	// A topic that has never been polled has no runtime row yet.
	runtime, err := c.Repo.Runtime(ctx, c.topic.ID)
	if err != nil {
		return err
	}
	reports, err := c.Repo.LatestReports(ctx, c.topic.ID)
	if err != nil {
		return err
	}
	interval := c.PollInterval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	parts, err := format.StatusParts(c.topic, players, overview, runtime, reports, c.now(), interval)
	if err != nil {
		return err
	}
	return c.send(ctx, parts)
}
