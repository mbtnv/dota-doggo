CREATE TABLE player_rank_history (
    player_id INTEGER NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    observed_at TIMESTAMPTZ NOT NULL,
    rank_tier INTEGER NOT NULL CHECK (rank_tier > 0),
    PRIMARY KEY (player_id, observed_at)
);

CREATE TABLE player_rank_sync (
    player_id INTEGER PRIMARY KEY REFERENCES players (id) ON DELETE CASCADE,
    last_attempt_at TIMESTAMPTZ NOT NULL,
    last_success_at TIMESTAMPTZ
);

CREATE INDEX ix_player_matches_ranked_activity ON player_matches (player_id, end_time)
    WHERE lobby_type = 7;
