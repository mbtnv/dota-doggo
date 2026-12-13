package format

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/domain"
)

func TestTurboAwardsStayWithTheirRowsAcrossPages(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	var players []domain.Player
	var games []domain.Match
	for i := range 23 {
		id := int64(i + 1)
		players = append(players, domain.Player{ID: id, DisplayName: fmt.Sprintf("Max <%d> & %s", id, strings.Repeat("🐕", 120))})
		games = append(games, domain.Match{ID: id, PlayerID: id, GameMode: 23, EndTime: start.Add(time.Hour), StartTime: start})
	}
	summaries := domain.ReportSummaries(players, domain.Month, start, end, games, nil, true)
	parts, err := (Formatter{}).ReportParts(summaries, domain.Month, domain.Constants{}, "UTC")
	if err != nil || len(parts) < 2 {
		t.Fatal(err, len(parts))
	}
	all := decodedText(t, parts)
	if strings.Count(all, "Турбовоин · 1 матч в Turbo") != len(players) || strings.Contains(all, "Max <") {
		t.Fatal("lost ties or raw label")
	}
	for _, p := range players {
		if strings.Count(all, escape(p.Label())+"</b><br>⚡ Турбовоин") != 1 {
			t.Fatal(p.ID)
		}
	}
	for i, part := range parts {
		msg, err := DecodeMessagePart(part)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(msg.HTML, fmt.Sprintf("Часть %d из %d", i+1, len(parts))) {
			t.Fatalf("missing page number on part %d", i+1)
		}
		if length, err := HTMLLength(msg.HTML); err != nil || length > TelegramTextLimit || strings.Count(msg.HTML, "<table ") != 1 || strings.Count(msg.HTML, "</table>") != 1 {
			t.Fatal(length, err)
		}
	}
}

func TestHighlightOnceEvenWhenGroupIsSplit(t *testing.T) {
	var group []Participant
	for i := range 10 {
		group = append(group, Participant{Player: domain.Player{ID: int64(i + 1), DisplayName: fmt.Sprintf("%d<&>%s", i, strings.Repeat("🐕", 180))}, Match: domain.Match{ID: 123, GameMode: 22, LobbyType: 7, RadiantWin: true}})
	}
	parts, err := (Formatter{}).NotificationParts(group, domain.Constants{}, "UTC", domain.Highlight{Kind: domain.DuoRun, Count: -3, PlayerID: 1, PartnerID: 2})
	if err != nil || len(parts) < 2 {
		t.Fatal(err, len(parts))
	}
	html := decodedText(t, parts)
	if strings.Contains(html, "<&>") || strings.Count(html, "3 поражения подряд") != 1 {
		t.Fatal("highlight unescaped or duplicated")
	}
}

func TestEventCardHasNoPVPScore(t *testing.T) {
	parts, err := (Formatter{}).MatchParts([]Participant{{Player: domain.Player{DisplayName: "Max"}, Match: domain.Match{GameMode: 23, LobbyType: 12, Deaths: 3}}}, domain.Constants{}, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	html := decodedText(t, parts)
	if !strings.Contains(html, "Событие") || !strings.Contains(html, "Смертей · 3") || strings.Contains(html, "Turbo") || strings.Contains(html, "Govnoedstvo") || strings.Contains(html, "K/D/A") {
		t.Fatal(html)
	}
}
