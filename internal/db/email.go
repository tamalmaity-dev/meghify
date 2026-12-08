package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// EmailQueueRowStatus values.
const (
	EmailQueued  = "queued"
	EmailSending = "sending"
	EmailSent    = "sent"
	EmailFailed  = "failed"
)

// EmailQueueRow is one queued notification email (one recipient) awaiting
// direct delivery with retries.
type EmailQueueRow struct {
	ID            string     `json:"id"`
	Recipient     string     `json:"recipient"`
	FromAddress   string     `json:"fromAddress"`
	FromName      string     `json:"fromName"`
	Subject       string     `json:"subject"`
	Body          string     `json:"body"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	NextAttemptAt time.Time  `json:"nextAttemptAt"`
	LastError     string     `json:"lastError,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	SentAt        *time.Time `json:"sentAt,omitempty"`
}

const emailQueueColumns = `id, recipient, from_address, from_name, subject, body,
	status, attempts, next_attempt_at, last_error, created_at, updated_at, sent_at`

func scanEmailQueueRow(scanner interface{ Scan(dest ...any) error }) (*EmailQueueRow, error) {
	var r EmailQueueRow
	var nextAttempt, created, updated string
	var sentAt sql.NullString
	err := scanner.Scan(&r.ID, &r.Recipient, &r.FromAddress, &r.FromName, &r.Subject,
		&r.Body, &r.Status, &r.Attempts, &nextAttempt, &r.LastError,
		&created, &updated, &sentAt)
	if err != nil {
		return nil, err
	}
	r.NextAttemptAt = Parse(nextAttempt)
	r.CreatedAt = Parse(created)
	r.UpdatedAt = Parse(updated)
	if sentAt.Valid && sentAt.String != "" {
		t := Parse(sentAt.String)
		r.SentAt = &t
	}
	return &r, nil
}

// EnqueueEmail stores one notification for the delivery worker.
func (s *Store) EnqueueEmail(ctx context.Context, row *EmailQueueRow) error {
	now := time.Now().UTC()
	if row.CreatedAt.IsZero() {
		row.CreatedAt = now
	}
	row.UpdatedAt = now
	if row.NextAttemptAt.IsZero() {
		row.NextAttemptAt = now
	}
	if row.Status == "" {
		row.Status = EmailQueued
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO email_queue (id, recipient, from_address, from_name, subject, body,
		     status, attempts, next_attempt_at, last_error, created_at, updated_at, sent_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.ID, row.Recipient, row.FromAddress, row.FromName, row.Subject, row.Body,
		row.Status, row.Attempts, Text(row.NextAttemptAt), row.LastError,
		Text(row.CreatedAt), Text(row.UpdatedAt), NullString(""))
	if err != nil {
		return fmt.Errorf("enqueue email: %w", err)
	}
	return nil
}

// ClaimDueEmails returns up to limit due queued rows and marks them sending
// with the attempt counted. Single-worker by design, so no lock contention.
func (s *Store) ClaimDueEmails(ctx context.Context, now time.Time, limit int) ([]*EmailQueueRow, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+emailQueueColumns+` FROM email_queue
		  WHERE status = ? AND next_attempt_at <= ? ORDER BY next_attempt_at ASC LIMIT ?`,
		EmailQueued, Text(now), limit)
	if err != nil {
		return nil, fmt.Errorf("claim due emails: %w", err)
	}
	defer rows.Close()
	var out []*EmailQueueRow
	for rows.Next() {
		row, err := scanEmailQueueRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, row := range out {
		row.Attempts++
		row.Status = EmailSending
		if _, err := s.db.ExecContext(ctx,
			`UPDATE email_queue SET status = ?, attempts = ?, updated_at = ? WHERE id = ?`,
			EmailSending, row.Attempts, Text(now), row.ID); err != nil {
			return nil, fmt.Errorf("claim due emails: %w", err)
		}
	}
	return out, nil
}

func (s *Store) updateEmailQueue(ctx context.Context, query string, args ...any) error {
	if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("update email queue: %w", err)
	}
	return nil
}

// MarkEmailSent records a successful delivery.
func (s *Store) MarkEmailSent(ctx context.Context, id string, at time.Time) error {
	return s.updateEmailQueue(ctx,
		`UPDATE email_queue SET status = ?, sent_at = ?, last_error = '', updated_at = ? WHERE id = ?`,
		EmailSent, Text(at), Text(at), id)
}

// MarkEmailRetry reschedules a failed attempt.
func (s *Store) MarkEmailRetry(ctx context.Context, id string, next time.Time, errText string) error {
	return s.updateEmailQueue(ctx,
		`UPDATE email_queue SET status = ?, next_attempt_at = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		EmailQueued, Text(next), truncateError(errText), Text(time.Now().UTC()), id)
}

// MarkEmailFailed terminally fails a row after exhausting retries.
func (s *Store) MarkEmailFailed(ctx context.Context, id string, errText string) error {
	return s.updateEmailQueue(ctx,
		`UPDATE email_queue SET status = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		EmailFailed, truncateError(errText), Text(time.Now().UTC()), id)
}

func truncateError(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

// PruneSentEmails drops delivered rows older than the cutoff.
func (s *Store) PruneSentEmails(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM email_queue WHERE status = ? AND sent_at IS NOT NULL AND sent_at < ?`,
		EmailSent, Text(before))
	if err != nil {
		return 0, fmt.Errorf("prune sent emails: %w", err)
	}
	return res.RowsAffected()
}
