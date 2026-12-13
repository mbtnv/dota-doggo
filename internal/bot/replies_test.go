package bot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/telegram"
)

type reportRepo struct{ Repository }

func (reportRepo) EnsureTopic(context.Context, int64, *int64, *string, string) (domain.Topic, error) {
	return domain.Topic{ID: 1, ChatID: -1, Timezone: "UTC"}, nil
}
func (reportRepo) Players(context.Context, int64) ([]domain.Player, error) {
	return []domain.Player{{ID: 1, DisplayName: "Max"}}, nil
}
func (reportRepo) Analytics(context.Context, []int64, time.Time, time.Time) ([]domain.Match, error) {
	return nil, nil
}
func (reportRepo) RankSummaries(context.Context, []int64, time.Time, time.Time) (map[int64]domain.RankSummary, error) {
	return nil, nil
}
func (reportRepo) Constants(context.Context) (domain.Constants, error) {
	return domain.Constants{}, nil
}

var errJournal = errors.New("report journal unavailable")

func (reportRepo) RecordReport(context.Context, int64, domain.ReportRun) error { return errJournal }

func TestReportJournalErrorDoesNotSendASecondReply(t *testing.T) {
	tg := &fakeTelegram{}
	h := Handler{Repo: reportRepo{}, Telegram: tg}
	err := h.Handle(t.Context(), telegram.Message{Chat: telegram.Chat{ID: -1, Type: "group"}, Text: "/report week"})
	if !errors.Is(err, errJournal) || len(tg.messages) != 1 {
		t.Fatalf("expected one report and a logged journal error, got %d messages, %v", len(tg.messages), err)
	}
}

type lostReply struct {
	Telegram
	calls int
}

func (l *lostReply) SendMessageParts(context.Context, domain.Topic, []string) ([]int64, error) {
	l.calls++
	return nil, errors.New("response lost")
}
func TestUncertainReplyDoesNotTriggerFallbackMessage(t *testing.T) {
	tg := &lostReply{}
	h := Handler{Repo: reportRepo{}, Telegram: tg}
	err := h.Handle(t.Context(), telegram.Message{Chat: telegram.Chat{ID: -1, Type: "group"}, Text: "/players"})
	if err == nil || tg.calls != 1 {
		t.Fatalf("expected one attempt, got %d, %v", tg.calls, err)
	}
}

type unavailableRepo struct{ Repository }

func (unavailableRepo) ClaimCommand(context.Context, int64, int64, int64) (bool, error) {
	return false, errors.New("database offline")
}

func TestClaimFailureKeepsHelpAvailableAndStopsMutations(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"/help", "Справка"}, {"/pause", "База данных недоступна"},
	} {
		tg := &fakeTelegram{}
		h := Handler{BotID: 123, Repo: unavailableRepo{}, Telegram: tg}
		err := h.Handle(t.Context(), telegram.Message{ID: 99, Text: tc.text, Chat: telegram.Chat{ID: -555, Type: "group"}, From: &telegram.User{ID: 11}})
		if err == nil || len(tg.messages) != 1 || !strings.Contains(tg.messages[0], tc.want) {
			t.Fatal(tc.text, tg.messages, err)
		}
	}
}
