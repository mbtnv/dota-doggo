package jobs

import (
	"context"
	"errors"
	"slices"
	"time"

	"dota-doggo/internal/domain"
	"dota-doggo/internal/format"
	"dota-doggo/internal/store/postgres"
	"github.com/jackc/pgx/v5"
)

// A step reports done when no more work is possible in the current poll.
type deliveryStep func(context.Context, *postgres.Store, domain.Topic) (done bool, err error)

// Each step commits either a stable snapshot or at most one acknowledged
// part. A later failure must not roll back an earlier acknowledgement.
func (w *Worker) runDelivery(ctx context.Context, topicID int64, step deliveryStep) error {
	for {
		if err := w.check(ctx); err != nil {
			return err
		}
		stepCtx, cancel := context.WithTimeout(ctx, time.Minute)
		var done bool
		err := postgres.WithinTopic(stepCtx, w.Pool, topicID, func(tx *postgres.Store, topic domain.Topic) error {
			var err error
			done, err = step(stepCtx, tx, topic)
			return err
		})
		cancel()
		if err != nil || done {
			return err
		}
	}
}

// Network/commit uncertainty can still produce duplicates.
func (w *Worker) sendPart(ctx context.Context, topic domain.Topic, part string) (int64, error) {
	if err := w.check(ctx); err != nil {
		return 0, err
	}
	ids, err := w.Sender.SendMessageParts(ctx, topic, []string{part})
	if err != nil {
		return 0, err
	}
	if len(ids) != 1 {
		return 0, errors.New("sender did not acknowledge exactly one message")
	}
	return ids[0], w.check(ctx)
}

func (w *Worker) deliverMatch(ctx context.Context, topicID, matchID int64, polled map[int64]bool, constants domain.Constants) error {
	return w.runDelivery(ctx, topicID, func(ctx context.Context, tx *postgres.Store, topic domain.Topic) (bool, error) {
		if topic.Paused {
			return true, nil
		}
		players, err := tx.Players(ctx, topic.ID)
		if err != nil {
			return false, err
		}
		d, err := tx.MatchDelivery(ctx, topic.ID, matchID)
		if errors.Is(err, pgx.ErrNoRows) {
			return w.prepareMatch(ctx, tx, topic, matchID, players, polled, constants)
		}
		if err != nil {
			return false, err
		}

		ready, waiting := pendingCursors(players, matchID, d.PlayerIDs, polled)
		if len(ready) == 0 {
			if waiting {
				return true, nil // Retry next poll without blocking unrelated games.
			}
			return true, tx.DeleteMatchDelivery(ctx, topic.ID, matchID)
		}

		if next := len(d.MessageIDs); next < len(d.Parts) {
			id, err := w.sendPart(ctx, topic, d.Parts[next])
			if err != nil {
				return false, err
			}
			if err := tx.AdvanceMatchDelivery(ctx, topic.ID, matchID, id); err != nil {
				return false, err
			}
			if next+1 < len(d.Parts) {
				return false, nil
			}
		}
		for _, id := range ready {
			if err := tx.AdvanceCursor(ctx, topic.ID, id, matchID); err != nil {
				return false, err
			}
		}
		if waiting {
			// A fully acknowledged snapshot is the receipt for participants
			// whose poll failed. Recovery advances only their cursors.
			return true, nil
		}
		return true, tx.DeleteMatchDelivery(ctx, topic.ID, matchID)
	})
}

func needsMatch(player domain.Player, matchID int64) bool {
	return player.LastSeenMatchID != nil && *player.LastSeenMatchID < matchID
}

// Recheck cursors under the lock after each part. Resync or untrack can
// make a pending notification obsolete between transactions.
func pendingCursors(players []domain.Player, matchID int64, participants []int64, polled map[int64]bool) (ready []int64, waiting bool) {
	for _, p := range players {
		if !needsMatch(p, matchID) || !slices.Contains(participants, p.ID) {
			continue
		}
		if polled[p.ID] {
			ready = append(ready, p.ID)
		} else {
			waiting = true
		}
	}
	return ready, waiting
}

func (w *Worker) prepareMatch(ctx context.Context, tx *postgres.Store, topic domain.Topic, matchID int64, players []domain.Player, polled map[int64]bool, constants domain.Constants) (bool, error) {
	matches, err := tx.MatchGroup(ctx, playerIDs(players), matchID)
	if err != nil {
		return false, err
	}
	groups := format.GroupMatches(players, matches)
	if len(groups) == 0 {
		return true, nil
	}
	// Include everyone shown on this card with an outstanding cursor, even
	// when another topic supplied their history during an OpenDota outage.
	var participants []int64
	ready := false
	for _, member := range groups[0] {
		p := member.Player
		if needsMatch(p, matchID) {
			participants = append(participants, p.ID)
			ready = ready || polled[p.ID]
		}
	}
	if !ready {
		return true, nil
	}
	var highlight domain.Highlight
	if matches[0].Mode() != domain.Event {
		end := matches[0].EndTime
		ids := make([]int64, 0, len(matches))
		for _, m := range matches {
			ids = append(ids, m.PlayerID)
		}
		history, err := tx.Analytics(ctx, ids, end.AddDate(0, 0, -90), end.Add(time.Microsecond))
		if err != nil {
			return false, err
		}
		highlight = domain.HighlightFor(matches, history)
	}
	parts, err := w.Formatter.NotificationParts(groups[0], constants, topic.Timezone, highlight)
	if err != nil {
		return false, err
	}
	return false, tx.CreateMatchDelivery(ctx, topic.ID, matchID, participants, parts)
}

func (w *Worker) deliverReport(ctx context.Context, topicID, deliveryID int64, constants domain.Constants, outcomes map[int64]bool) error {
	return w.runDelivery(ctx, topicID, func(ctx context.Context, tx *postgres.Store, topic domain.Topic) (bool, error) {
		d, err := tx.ReportDelivery(ctx, deliveryID)
		if errors.Is(err, pgx.ErrNoRows) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		players, err := tx.Players(ctx, topic.ID)
		if err != nil {
			return false, err
		}
		if len(players) == 0 {
			return true, tx.DeleteReportDelivery(ctx, d.ID)
		}
		if d.Parts == nil {
			return w.prepareReport(ctx, tx, topic, d, players, constants, outcomes)
		}
		if next := len(d.MessageIDs); next < len(d.Parts) {
			id, err := w.sendPart(ctx, topic, d.Parts[next])
			if err != nil {
				return false, err
			}
			if err := tx.AdvanceReportDelivery(ctx, d.ID, id); err != nil {
				return false, err
			}
			d.MessageIDs = append(d.MessageIDs, id)
			if len(d.MessageIDs) < len(d.Parts) {
				return false, nil
			}
		}
		// Empty days are sealed silently, but only after successful loading.
		run := domain.ReportRun{Period: d.Period, Trigger: "auto", Start: d.Start, End: d.End}
		if n := len(d.MessageIDs); n > 0 {
			run.MessageID = &d.MessageIDs[n-1]
		}
		if err := tx.RecordReport(ctx, topic.ID, run); err != nil {
			return false, err
		}
		return true, tx.DeleteReportDelivery(ctx, d.ID)
	})
}

func (w *Worker) prepareReport(ctx context.Context, tx *postgres.Store, topic domain.Topic, d postgres.ReportDelivery, players []domain.Player, constants domain.Constants, outcomes map[int64]bool) (bool, error) {
	if !topic.Paused {
		state, err := tx.Runtime(ctx, topic.ID)
		if err != nil {
			return false, err
		}
		inFlight := state.StartedAt != nil && (state.FinishedAt == nil || state.FinishedAt.Before(*state.StartedAt))
		if (outcomes != nil && !outcomes[topic.ID]) || state.Error != nil || inFlight {
			return true, nil // Keep this exact period, including across restarts.
		}
	}
	period := domain.Period(d.Period)
	ids := playerIDs(players)
	matches, err := tx.Analytics(ctx, ids, d.Start, d.End)
	if err != nil {
		return false, err
	}
	ranks, err := tx.RankSummaries(ctx, ids, d.Start, d.End)
	if err != nil {
		return false, err
	}
	summaries := domain.ReportSummaries(players, period, d.Start, d.End, matches, ranks, true)
	parts, err := w.Formatter.ReportParts(summaries, period, constants, topic.Timezone)
	if err != nil {
		return false, err
	}
	// Anchor the year to the queued December, including delayed deliveries.
	// The same snapshot and acknowledgement sequence cover both reports.
	if period == domain.Month {
		zone, err := time.LoadLocation(topic.Timezone)
		if err != nil {
			return false, err
		}
		month := d.Start.In(zone).AddDate(0, 0, 14)
		if month.Month() == time.December {
			start := time.Date(month.Year(), 1, 1, 0, 0, 0, 0, zone)
			year, err := tx.Analytics(ctx, ids, start, d.End)
			if err != nil {
				return false, err
			}
			a := format.Analysis{Players: players, Constants: constants, Start: start, Zone: topic.Timezone}
			wrapped, err := a.WrappedParts(domain.ByMode(year, ""), true)
			if err != nil {
				return false, err
			}
			parts = append(parts, wrapped...)
		}
	}
	return false, tx.PrepareReportDelivery(ctx, d.ID, parts)
}
