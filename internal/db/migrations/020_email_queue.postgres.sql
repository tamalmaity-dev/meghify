-- 020_email_queue: durable queue for direct-mode email delivery (postgres
-- dialect). One row per recipient; the notify worker delivers with
-- retries/backoff.

CREATE TABLE email_queue (
    id             TEXT PRIMARY KEY,
    recipient      TEXT NOT NULL DEFAULT '',
    from_address   TEXT NOT NULL DEFAULT '',
    from_name      TEXT NOT NULL DEFAULT '',
    subject        TEXT NOT NULL DEFAULT '',
    body           TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'queued',  -- queued | sending | sent | failed
    attempts       INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at        TIMESTAMPTZ
);
CREATE INDEX idx_email_queue_due ON email_queue(status, next_attempt_at);
