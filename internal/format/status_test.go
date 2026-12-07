package format

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/domain"
)

func TestStatusExplainsStalePollAndGracePeriods(t *testing.T) {
	now := time.Now().UTC()
	stale := now.Add(-30 * time.Minute)
	started := now.Add(-time.Hour)
	recent := now.Add(-time.Minute)
	topic := domain.Topic{CreatedAt: started, Timezone: "UTC"}
	for _, tc := range []struct {
		name, want string
		state      domain.RuntimeStatus
		paused     bool
	}{
		{"stopped during poll", "Опросы задерживаются", domain.RuntimeStatus{StartedAt: &started, WatchSince: stale}, false},
		{"fresh attempt without recent success", "Опросы задерживаются", domain.RuntimeStatus{StartedAt: &recent, SucceededAt: &stale, WatchSince: stale}, false},
		{"never started", "Опросы задерживаются", domain.RuntimeStatus{WatchSince: stale}, false},
		{"recent poll", "Опрос выполняется", domain.RuntimeStatus{StartedAt: &recent, WatchSince: recent}, false},
		{"paused", "на паузе", domain.RuntimeStatus{StartedAt: &started, WatchSince: stale}, true},
		{"resumed", "после возобновления", domain.RuntimeStatus{StartedAt: &started, WatchSince: recent, ResumedAt: &recent}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			topic.Paused = tc.paused
			parts, err := StatusParts(topic, nil, domain.MatchesOverview{}, tc.state, nil, now, 10*time.Minute)
			if err != nil || len(parts) != 1 {
				t.Fatal(parts, err)
			}
			part, err := DecodeMessagePart(parts[0])
			if err != nil || part.Format != RichHTMLFormat || !strings.Contains(part.HTML, tc.want) || (tc.want != "Опрос выполняется" && strings.Contains(part.HTML, "Опрос выполняется")) {
				t.Fatal(part, err)
			}
		})
	}
}

func TestStatusPaginatesPlayerTableAndEscapesDiagnostics(t *testing.T) {
	now := time.Now()
	players := make([]domain.Player, 45)
	for i := range players {
		players[i] = domain.Player{DisplayName: fmt.Sprintf("игрок <%d>", i), AccountID: int64(i + 1)}
	}
	message := strings.Repeat("<&>", 2000) + "конец"
	state := domain.RuntimeStatus{WatchSince: now, Error: &message}
	parts, err := StatusParts(domain.Topic{Timezone: "UTC", CreatedAt: now}, players, domain.MatchesOverview{}, state, nil, now, time.Minute)
	if err != nil || len(parts) < 4 {
		t.Fatal(len(parts), err)
	}
	var all strings.Builder
	for _, part := range parts {
		decoded, err := DecodeMessagePart(part)
		if err != nil || decoded.Format != RichHTMLFormat {
			t.Fatal(decoded, err)
		}
		if strings.Contains(decoded.HTML, "История игроков") && (!strings.Contains(decoded.HTML, "<table striped compact>") || !strings.Contains(decoded.HTML, "</table></details>")) {
			t.Fatal(decoded.HTML)
		}
		all.WriteString(decoded.HTML)
	}
	for i := range players {
		if strings.Count(all.String(), fmt.Sprintf("игрок &lt;%d&gt;", i)) != 1 {
			t.Fatal("lost or duplicated player", i)
		}
	}
	if !strings.Contains(all.String(), "конец") || strings.Contains(all.String(), "<&>") {
		t.Fatal("missing or unescaped diagnostic")
	}
}
