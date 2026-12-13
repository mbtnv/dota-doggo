-- A redelivered command keeps its message ID, even across a bot restart.
CREATE TABLE command_receipts (
    bot_id BIGINT NOT NULL,
    chat_id BIGINT NOT NULL,
    message_id BIGINT NOT NULL,
    claimed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_id, chat_id, message_id)
);
CREATE INDEX ix_command_receipts_claimed_at ON command_receipts (claimed_at);
