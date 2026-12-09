package postgres

import (
	"context"
	"time"

	"dota-doggo/internal/domain"
)

type RankSyncPlayer struct {
	ID        int64
	AccountID int64
}

// RankSyncDue finds each account once and uses its first unpaused topic's
// midnight so a daily refresh can precede the previous day's report.
func (s *Store) RankSyncDue(ctx context.Context, now time.Time) ([]RankSyncPlayer, error) {
	activeSince := now.Add(-48 * time.Hour)
	weeklyCutoff := now.Add(-7 * 24 * time.Hour)
	rows, err := s.db.Query(ctx, `
		SELECT p.id, p.dota_account_id, topic.timezone, r.last_success_at
		FROM players p
		JOIN LATERAL (
		    SELECT t.timezone
		    FROM topic_players tp JOIN tracked_topics t ON t.id = tp.topic_id
		    WHERE tp.player_id = p.id AND NOT t.is_paused
		    ORDER BY t.id LIMIT 1
		) topic ON true
		LEFT JOIN player_rank_sync r ON r.player_id = p.id
		WHERE (r.last_attempt_at IS NULL OR r.last_attempt_at <= $1 OR r.last_attempt_at <= r.last_success_at)
		AND (r.last_success_at IS NULL OR r.last_success_at <= $2 OR EXISTS (
		    SELECT 1 FROM player_matches m
		    WHERE m.player_id = p.id AND m.lobby_type = 7 AND m.end_time BETWEEN $3 AND $4
		))
		ORDER BY r.last_attempt_at NULLS FIRST, p.id`,
		now.Add(-time.Hour), weeklyCutoff, activeSince, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []RankSyncPlayer
	for rows.Next() {
		var player RankSyncPlayer
		var timezone string
		var lastSuccess *time.Time
		if err := rows.Scan(&player.ID, &player.AccountID, &timezone, &lastSuccess); err != nil {
			return nil, err
		}
		if lastSuccess != nil && lastSuccess.After(weeklyCutoff) {
			start, _, err := domain.Day.Bounds(now, timezone, false)
			if err != nil {
				// Keep one invalid legacy timezone from blocking other accounts.
				start = now.UTC().Truncate(24 * time.Hour)
			}
			if !lastSuccess.Before(start) {
				continue
			}
		}
		due = append(due, player)
	}
	return due, rows.Err()
}

func (s *Store) StartRankSync(ctx context.Context, playerID int64, attemptedAt time.Time) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO player_rank_sync (player_id, last_attempt_at) VALUES ($1, $2)
		ON CONFLICT (player_id) DO UPDATE SET last_attempt_at = EXCLUDED.last_attempt_at`, playerID, attemptedAt)
	return err
}

// SaveRankHistory merges the response and records a successful refresh in one
// statement. Missing entries in a later response never erase earlier history.
func (s *Store) SaveRankHistory(ctx context.Context, playerID int64, syncedAt time.Time, points []domain.RankPoint) error {
	times := make([]time.Time, len(points))
	tiers := make([]int, len(points))
	for i, point := range points {
		times[i], tiers[i] = point.ObservedAt, point.Tier
	}
	_, err := s.db.Exec(ctx, `
		WITH imported AS (
		    INSERT INTO player_rank_history (player_id, observed_at, rank_tier)
		    SELECT DISTINCT ON (observed_at) $1, observed_at, rank_tier
		    FROM unnest($3::timestamptz[], $4::integer[]) WITH ORDINALITY AS p(observed_at, rank_tier, position)
		    ORDER BY observed_at, position DESC
		    ON CONFLICT (player_id, observed_at) DO UPDATE SET rank_tier = EXCLUDED.rank_tier
		    WHERE player_rank_history.rank_tier <> EXCLUDED.rank_tier
		)
		UPDATE player_rank_sync SET last_success_at = $2 WHERE player_id = $1`, playerID, syncedAt, times, tiers)
	return err
}

// RankSummaries reads the last known rank before start and any observations
// inside [start, end). Reading both in one statement gives a consistent view.
func (s *Store) RankSummaries(ctx context.Context, playerIDs []int64, start, end time.Time) (map[int64]domain.RankSummary, error) {
	rows, err := s.db.Query(ctx, `
		SELECT p.id, point.observed_at, point.rank_tier, sync.last_success_at,
		       sync.player_id IS NOT NULL AND (sync.last_success_at IS NULL OR sync.last_attempt_at > sync.last_success_at)
		FROM players p
		LEFT JOIN player_rank_sync sync ON sync.player_id = p.id
		LEFT JOIN LATERAL (
		    (SELECT observed_at, rank_tier FROM player_rank_history
		     WHERE player_id = p.id AND observed_at < $2 ORDER BY observed_at DESC LIMIT 1)
		    UNION ALL
		    SELECT observed_at, rank_tier FROM player_rank_history
		    WHERE player_id = p.id AND observed_at >= $2 AND observed_at < $3
		) point ON true
		WHERE p.id = ANY($1) AND (sync.player_id IS NOT NULL OR point.rank_tier IS NOT NULL)
		ORDER BY p.id, point.observed_at`, playerIDs, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ranks := make(map[int64]domain.RankSummary)
	for rows.Next() {
		var playerID int64
		var observedAt *time.Time
		var tier *int
		var syncedAt *time.Time
		var pending bool
		if err := rows.Scan(&playerID, &observedAt, &tier, &syncedAt, &pending); err != nil {
			return nil, err
		}
		rank := ranks[playerID]
		rank.SyncedAt, rank.SyncPending = syncedAt, pending
		if tier != nil {
			if observedAt.Before(start) {
				rank.StartTier = *tier
			}
			if rank.EndTier != 0 && rank.EndTier != *tier {
				rank.Changes++
			}
			rank.EndTier = *tier
		}
		ranks[playerID] = rank
	}
	return ranks, rows.Err()
}
