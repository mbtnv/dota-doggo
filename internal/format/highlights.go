package format

import (
	"fmt"

	"dota-doggo/internal/domain"
)

func modeLabel(m domain.Mode) string {
	switch m {
	case domain.Ranked:
		return "Рейтинг"
	case domain.Normal:
		return "Обычные"
	case domain.Turbo:
		return "Turbo"
	case domain.Event:
		return "События"
	default:
		return ""
	}
}

func awardName(kind domain.AwardKind) string {
	return [...]string{
		domain.TurboWarrior: "⚡ Турбовоин",
		domain.Champion:     "👑 Король винрейта",
		domain.Feeder:       "🪦 Спонсор противника",
		domain.Marathon:     "🌙 Ещё одну и спать",
		domain.GoldenDog:    "🐕 Золотой говноед",
		domain.BestDuo:      "🤝 Сыгрались",
	}[kind]
}

func awardValue(a domain.Award) string {
	switch a.Kind {
	case domain.TurboWarrior:
		return fmt.Sprintf("%d %s в Turbo", a.Games, plural(a.Games, "матч", "матча", "матчей"))
	case domain.Marathon:
		return fmt.Sprintf("%.0f за сессию", a.Value)
	case domain.Feeder:
		return fmt.Sprintf("Смертей за период — %.0f", a.Value)
	case domain.GoldenDog:
		return fmt.Sprintf("Среднее Govnoedstvo %.1f%% за %d %s", a.Value, a.Games, plural(a.Games, "игру", "игры", "игр"))
	default:
		return fmt.Sprintf("%.1f%% побед за %d %s", a.Value, a.Games, plural(a.Games, "игру", "игры", "игр"))
	}
}

func plural(n int, one, few, many string) string {
	if n%100 < 11 || n%100 > 14 {
		switch n % 10 {
		case 1:
			return one
		case 2, 3, 4:
			return few
		}
	}
	return many
}

func highlightText(h domain.Highlight, group []Participant, c domain.Constants) string {
	if h.Kind == domain.NoHighlight {
		return ""
	}
	var name, partner string
	for _, p := range group {
		if p.Player.ID == h.PlayerID {
			name = p.Player.Label()
		}
		if p.Player.ID == h.PartnerID {
			partner = p.Player.Label()
		}
	}
	n := h.Count
	switch h.Kind {
	case domain.DuoRun, domain.PersonalRun:
		if h.Kind == domain.DuoRun {
			name += " и " + partner
		}
		if n > 0 {
			return fmt.Sprintf("🔥 %s — %d %s подряд. Поиск пока не трогать, он настроен.", name, n, plural(n, "победа", "победы", "побед"))
		}
		return fmt.Sprintf("🪦 %s — %d %s подряд. Кнопка «Найти игру» уже просит пощады.", name, -n, plural(-n, "поражение", "поражения", "поражений"))
	case domain.BrokenCurse:
		return fmt.Sprintf("🐾 %s наконец выиграл! До этого — %d %s подряд. Доту можно не переустанавливать.", name, n, plural(n, "поражение", "поражения", "поражений"))
	case domain.KillRecord:
		return fmt.Sprintf("🏆 %s побил личный рекорд убийств за 90 дней — %d. До этого было %d.", name, n, h.Previous)
	case domain.HeroForm:
		hero := Hero(h.HeroID, c)
		if n <= 2 {
			return fmt.Sprintf("🐕 %s на %s — %d %s за последние 10 игр. А ведь можно забанить самому.", name, hero, n, plural(n, "победа", "победы", "побед"))
		}
		return fmt.Sprintf("🎯 %s на %s выиграл %d из последних 10 игр. Спам героя официально одобрен.", name, hero, n)
	case domain.Immortal:
		return fmt.Sprintf("🛡 Бессмертный — %s. %d мин без единой смерти. Курьер завидует.", name, n)
	case domain.Feeding:
		return fmt.Sprintf("🪦 %s — %d %s за матч. Пора оформлять абонемент на фонтан.", name, n, plural(n, "смерть", "смерти", "смертей"))
	case domain.LongSession:
		return fmt.Sprintf("🌙 %s уже на %d-й игре за сессию. «Ещё одну и спать» звучит всё убедительнее.", name, n)
	}
	return ""
}
