package bot

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
)

func calendarPeriod(s string) (domain.Period, bool) {
	switch s {
	case "yesterday":
		return domain.Day, true
	case "lastweek":
		return domain.Week, true
	case "lastmonth":
		return domain.Month, true
	case "lastyear":
		return domain.Year, true
	}
	return domain.Period(s), false
}

type options struct {
	mode domain.Mode
	days int
}

// Stop parsing at the first positional argument so an alias can contain spaces.
func parseOptions(s string) (options, string, string) {
	var opt options
	for strings.HasPrefix(s, "--") {
		arg, tail := first(s)
		if arg == "--" {
			return opt, tail, ""
		}
		key, val, _ := strings.Cut(arg, "=")
		switch key {
		case "--mode":
			if opt.mode != "" || !slices.Contains(domain.Modes[:], domain.Mode(val)) {
				return opt, "", "Укажите один режим — --mode=ranked, --mode=normal, --mode=turbo или --mode=event."
			}
			opt.mode = domain.Mode(val)
		case "--days":
			days, err := strconv.Atoi(val)
			if err != nil || days < 1 || days > 365 || opt.days != 0 {
				return opt, "", "Укажите --days от 1 до 365, например --days=30."
			}
			opt.days = days
		default:
			return opt, "", "Проверьте параметры команды в /help."
		}
		s = tail
	}
	return opt, s, ""
}

func analyticsPlayers(name, args string, players []domain.Player) ([]domain.Player, string) {
	switch name {
	case "compare":
		a, b, pipe := strings.Cut(args, "|")
		if !pipe {
			a, b = first(args)
		}
		var out []domain.Player
		for _, v := range []string{a, b} {
			v = strings.TrimSpace(v)
			if v == "" {
				return nil, "Пример /compare Max Sega или /compare mid carry | hard support"
			}
			p, msg := choose(players, v)
			if msg != "" {
				return nil, msg
			}
			out = append(out, p[0])
		}
		if out[0].ID == out[1].ID {
			return nil, "Укажите двух разных игроков."
		}
		return out, ""
	case "profile", "heroes":
		if args == "" {
			return nil, "Укажите account ID или alias, например /" + name + " Max."
		}
	case "session", "wrapped":
	default:
		if args != "" {
			return nil, "Укажите период, например /" + name + " month."
		}
	}
	return choose(players, args)
}

func (c *command) analytics(ctx context.Context, players []domain.Player) error {
	args := c.args
	zone, err := time.LoadLocation(c.topic.Timezone)
	if err != nil {
		return err
	}
	now := c.now().In(zone)
	var period domain.Period
	var previous bool
	word, tail := first(args)
	year := now.Year()
	if c.name == "wrapped" {
		if word == "lastyear" {
			year--
			args = tail
		} else if word == "year" {
			args = tail
		} else if word != "" && !strings.HasPrefix(word, "--") {
			year, err = strconv.Atoi(word)
			if err != nil || len(word) != 4 || year < 1 || year > now.Year() {
				return c.reply(ctx, "Укажите год до текущего включительно, year или lastyear. Пример /wrapped 2026 Max.")
			}
			args = tail
		}
	} else if c.name == "duos" || c.name == "records" || c.name == "awards" || word == "year" || word == "lastyear" {
		period, previous = calendarPeriod(word)
		if period.Valid() {
			args = tail
		}
	}
	opts, filter, msg := parseOptions(args)
	if msg != "" {
		return c.reply(ctx, msg)
	}
	if opts.days != 0 && c.name == "wrapped" {
		return c.reply(ctx, "Для /wrapped укажите год, например /wrapped 2026.")
	}
	if opts.days != 0 && period.Valid() {
		return c.reply(ctx, "Выберите календарный период или --days.")
	}
	selected, msg := analyticsPlayers(c.name, filter, players)
	if msg != "" {
		return c.reply(ctx, msg)
	}
	if len(selected) == 0 {
		return c.reply(ctx, "В этом topic пока нет игроков.")
	}
	end := now
	var start time.Time
	if !period.Valid() && c.name == "awards" && opts.days == 0 {
		period = domain.Week
	}
	switch {
	case c.name == "wrapped":
		start = time.Date(year, 1, 1, 0, 0, 0, 0, zone)
		if year < now.Year() {
			end = start.AddDate(1, 0, 0)
		}
	case period.Valid():
		start, end, err = period.Bounds(now, c.topic.Timezone, previous)
		if err != nil {
			return err
		}
		if end.After(now) {
			end = now
		}
	case c.name == "records" && opts.days == 0: // zero time selects all stored games
	default:
		if opts.days == 0 {
			opts.days = 30
		}
		start = now.AddDate(0, 0, -opts.days)
	}
	queryStart := start
	if c.name == "profile" {
		if period == domain.Year {
			queryStart = start.In(zone).AddDate(-1, 0, 0)
		} else {
			queryStart = start.AddDate(0, 0, -opts.days)
		}
	}
	playerIDs := ids(selected)
	matches, err := c.Repo.Analytics(ctx, playerIDs, queryStart, end)
	if err != nil {
		return err
	}
	a := format.Analysis{Title: c.title, Players: selected, Start: start, End: end, Zone: c.topic.Timezone}
	if c.name == "profile" {
		ranks, err := c.Repo.RankSummaries(ctx, playerIDs, start, end)
		if err != nil {
			return err
		}
		if rank, ok := ranks[selected[0].ID]; ok {
			a.Rank = &rank
		}
	}
	if c.name == "heroes" || c.name == "profile" || c.name == "records" || c.name == "wrapped" {
		a.Constants, err = c.Repo.Constants(ctx)
		if err != nil {
			return err
		}
	}
	var parts []string
	groups := domain.ByMode(matches, opts.mode)
	if c.name == "wrapped" {
		parts, err = a.WrappedParts(groups, filter == "")
	} else {
		parts, err = a.Parts(c.name, groups)
	}
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		switch c.name {
		case "duos":
			return c.reply(ctx, "Пока нет пар с тремя играми на одной стороне в одном режиме за этот период.")
		case "awards":
			return c.reply(ctx, "Наград пока нет. Для «Турбовоина» хватит одной игры в Turbo. Остальные номинации начинаются с пяти игр в одном режиме.")
		default:
			return c.reply(ctx, "Для выбранного периода и режима данных нет.")
		}
	}
	return c.send(ctx, parts)
}
