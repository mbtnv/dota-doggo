package format

import (
	"fmt"

	"dota-doggo/internal/domain"
)

func RankName(tier int) string {
	if tier == 80 {
		return "Титан"
	}
	medals := [...]string{"", "Рекрут", "Страж", "Рыцарь", "Герой", "Легенда", "Древний", "Божество"}
	stars := [...]string{"", "I", "II", "III", "IV", "V"}
	medal, star := tier/10, tier%10
	if medal < 1 || medal >= len(medals) || star < 1 || star >= len(stars) {
		return fmt.Sprintf("Медаль %d", tier)
	}
	return medals[medal] + " " + stars[star]
}

func rankLine(rank *domain.RankSummary) string {
	if rank == nil || rank.EndTier == 0 {
		return "Нет данных"
	}
	text := RankName(rank.EndTier)
	switch {
	case rank.StartTier == 0:
		text += " · на начало нет данных"
	case rank.Changes == 0:
		return text + " · без изменений"
	default:
		text = RankName(rank.StartTier) + " → " + text
		if rank.EndTier > rank.StartTier {
			text += " ↑"
		} else if rank.EndTier < rank.StartTier {
			text += " ↓"
		}
	}
	if rank.Changes > 1 {
		text += fmt.Sprintf(" · изменений: %d", rank.Changes)
	}
	return text
}
