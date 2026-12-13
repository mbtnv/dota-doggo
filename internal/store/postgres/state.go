package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"dota-doggo/internal/domain"
	"github.com/jackc/pgx/v5"
)

const pollStateFrom = ` FROM tracked_topics t
	LEFT JOIN topic_runtime_state r ON r.topic_id=t.id
	LEFT JOIN topic_poll_watch w ON w.topic_id=t.id `
const watchSince = "GREATEST(t.created_at,r.last_poll_succeeded_at,w.resumed_at)"
const pollAlertDue = `NOT t.is_paused AND EXISTS(SELECT 1 FROM topic_players p WHERE p.topic_id=t.id)
	AND ` + watchSince + ` <= $1 AND w.alerted_for IS DISTINCT FROM ` + watchSince

// ClaimCommand reserves an incoming Telegram message before any side effects.
// Prune old keys opportunistically, without storing text or user profiles.
func (s *Store) ClaimCommand(ctx context.Context, botID, chatID, messageID int64) (bool, error) {
	tag, err := s.db.Exec(ctx, `
		WITH expired AS (
			DELETE FROM command_receipts WHERE claimed_at < now() - interval '48 hours'
			    AND (bot_id, chat_id, message_id) <> ($1, $2, $3)
		)
		INSERT INTO command_receipts (bot_id, chat_id, message_id) VALUES ($1, $2, $3)
		ON CONFLICT (bot_id, chat_id, message_id) DO UPDATE SET claimed_at = now()
		    WHERE command_receipts.claimed_at < now() - interval '48 hours'`, botID, chatID, messageID)
	return tag.RowsAffected() == 1, err
}

func (s *Store) Runtime(ctx context.Context, topicID int64) (domain.RuntimeStatus, error) {
	var state domain.RuntimeStatus
	row := s.db.QueryRow(ctx, `SELECT r.last_poll_started_at,r.last_poll_finished_at,r.last_poll_succeeded_at,
		r.last_poll_error,w.resumed_at,`+watchSince+pollStateFrom+"WHERE t.id=$1", topicID)
	err := row.Scan(&state.StartedAt, &state.FinishedAt, &state.SucceededAt, &state.Error, &state.ResumedAt, &state.WatchSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return state, nil
	}
	return state, err
}

func (s *Store) DuePollAlerts(ctx context.Context, cutoff time.Time) ([]domain.Topic, error) {
	rows, err := s.db.Query(ctx, "SELECT t.id,t.telegram_chat_id,t.telegram_thread_id"+pollStateFrom+"WHERE "+pollAlertDue+" ORDER BY t.id", cutoff)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Topic, error) {
		var topic domain.Topic
		err := row.Scan(&topic.ID, &topic.ChatID, &topic.ThreadID)
		return topic, err
	})
}

// ClaimPollAlert only serializes senders on the watch row, independently
// of the worker's topic and player locks. A failed send rolls back the claim.
func (s *Store) ClaimPollAlert(ctx context.Context, topicID int64, cutoff time.Time) (bool, error) {
	tag, err := s.db.Exec(ctx, `INSERT INTO topic_poll_watch(topic_id,alerted_for)
		SELECT t.id,`+watchSince+pollStateFrom+"WHERE t.id=$2 AND "+pollAlertDue+`
		ON CONFLICT(topic_id) DO UPDATE SET alerted_for=EXCLUDED.alerted_for
		WHERE (topic_poll_watch.alerted_for IS NULL OR topic_poll_watch.alerted_for < EXCLUDED.alerted_for)
		AND (topic_poll_watch.resumed_at IS NULL OR topic_poll_watch.resumed_at <= EXCLUDED.alerted_for)`, cutoff, topicID)
	return tag.RowsAffected() == 1, err
}

func (s *Store) MarkStarted(ctx context.Context, topicID int64, at time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO topic_runtime_state(topic_id,last_poll_started_at,created_at,updated_at)
	 VALUES($1,$2,now(),now()) ON CONFLICT(topic_id) DO UPDATE SET last_poll_started_at=$2,last_poll_error=NULL,updated_at=now()`, topicID, at)
	return err
}
func (s *Store) MarkFinished(ctx context.Context, topicID int64, started, finished time.Time, message *string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO topic_runtime_state(topic_id,last_poll_started_at,last_poll_finished_at,last_poll_succeeded_at,last_poll_error,created_at,updated_at)
	 VALUES($1,$2,$3::timestamptz,CASE WHEN $4::text IS NULL THEN $3::timestamptz ELSE NULL END,$4,now(),now())
	 ON CONFLICT(topic_id) DO UPDATE SET last_poll_started_at=$2,last_poll_finished_at=$3,
	 last_poll_succeeded_at=CASE WHEN $4::text IS NULL THEN $3::timestamptz ELSE topic_runtime_state.last_poll_succeeded_at END,
	 last_poll_error=$4,updated_at=now()`, topicID, started, finished, message)
	return err
}
func (s *Store) HasReport(ctx context.Context, topicID int64, period string, start, end time.Time) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM report_runs WHERE topic_id=$1 AND period_type=$2 AND period_start=$3 AND period_end=$4)", topicID, period, start, end).Scan(&exists)
	return exists, err
}
func (s *Store) RecordReport(ctx context.Context, topicID int64, run domain.ReportRun) error {
	_, err := s.db.Exec(ctx, `INSERT INTO report_runs(topic_id,period_type,period_start,period_end,trigger_source,telegram_message_id,created_at)
	 VALUES($1,$2,$3,$4,$5,$6,now())`, topicID, run.Period, run.Start, run.End, run.Trigger, run.MessageID)
	return err
}
func (s *Store) LatestReports(ctx context.Context, topicID int64) ([]domain.ReportRun, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON(period_type) period_type,trigger_source,period_start,period_end,created_at,telegram_message_id
	 FROM report_runs WHERE topic_id=$1 AND period_type IN ('day','week','month','year') ORDER BY period_type,created_at DESC,id DESC`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ReportRun
	for rows.Next() {
		var r domain.ReportRun
		if err := rows.Scan(&r.Period, &r.Trigger, &r.Start, &r.End, &r.CreatedAt, &r.MessageID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) ConstantsUpdatedAt(ctx context.Context, resource string) (*time.Time, error) {
	var at *time.Time
	err := s.db.QueryRow(ctx, "SELECT max(updated_at) FROM constant_entries WHERE resource=$1", resource).Scan(&at)
	return at, err
}
func (s *Store) SaveConstants(ctx context.Context, entries []domain.ConstantEntry) error {
	if len(entries) == 0 {
		return nil
	}
	type row struct {
		Resource   string          `json:"resource"`
		Code       int             `json:"code"`
		Name       string          `json:"name"`
		RawPayload json.RawMessage `json:"raw_payload"`
	}
	rows := make([]row, 0, len(entries))
	for _, e := range entries {
		raw := e.RawPayload
		if len(raw) == 0 {
			raw = []byte("{}")
		}
		rows = append(rows, row{e.Resource, e.Code, e.Name, raw})
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO constant_entries(resource,code,name,raw_payload,created_at,updated_at)
	 SELECT resource,code,name,raw_payload::json,now(),now() FROM jsonb_to_recordset($1::jsonb) AS x(resource text,code integer,name text,raw_payload jsonb)
	 ON CONFLICT(resource,code) DO UPDATE SET name=excluded.name,raw_payload=excluded.raw_payload,updated_at=now()`, payload)
	return err
}
func (s *Store) Constants(ctx context.Context) (domain.Constants, error) {
	c := domain.Constants{Heroes: map[int]string{}, GameModes: map[int]string{}, LobbyTypes: map[int]string{}}
	rows, err := s.db.Query(ctx, "SELECT resource,code,name FROM constant_entries ORDER BY resource,code")
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var resource, name string
		var code int
		if err := rows.Scan(&resource, &code, &name); err != nil {
			return c, err
		}
		switch resource {
		case "heroes":
			c.Heroes[code] = name
		case "game_mode":
			c.GameModes[code] = name
		case "lobby_type":
			c.LobbyTypes[code] = name
		}
	}
	return c, rows.Err()
}
