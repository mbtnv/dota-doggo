CREATE TABLE topic_poll_watch (
    topic_id INTEGER PRIMARY KEY REFERENCES tracked_topics(id) ON DELETE CASCADE,
    resumed_at TIMESTAMPTZ,
    alerted_for TIMESTAMPTZ
);
