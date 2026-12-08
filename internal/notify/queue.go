package notify

import (
	"context"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

// maxDirectAttempts bounds delivery retries per queued email.
const maxDirectAttempts = 8

var directBackoff = []time.Duration{
	1 * time.Minute, 5 * time.Minute, 15 * time.Minute, 1 * time.Hour,
	4 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// Start runs the delivery worker until ctx is done: every tick it claims
// due queued emails and delivers them (direct MX delivery in direct mode,
// provider SMTP otherwise), with exponential-backoff retries.
func (s *Service) Start(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.processDue(ctx)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.processDue(ctx)
		}
	}
}

func (s *Service) processDue(ctx context.Context) {
	cfg, err := s.LoadConfig(ctx)
	if err != nil || !cfg.Enabled {
		return
	}
	now := time.Now().UTC()
	rows, err := s.store.ClaimDueEmails(ctx, now, 5)
	if err != nil {
		s.logger.Debug("email worker: claim failed", "error", err)
		return
	}
	for _, row := range rows {
		if err := s.deliverRow(ctx, cfg, row); err != nil {
			if row.Attempts >= maxDirectAttempts {
				_ = s.store.MarkEmailFailed(ctx, row.ID, err.Error())
				s.logger.Warn("email delivery failed permanently", "to", row.Recipient, "attempts", row.Attempts, "error", err)
			} else {
				_ = s.store.MarkEmailRetry(ctx, row.ID, now.Add(backoffFor(row.Attempts)), err.Error())
			}
			continue
		}
		_ = s.store.MarkEmailSent(ctx, row.ID, time.Now().UTC())
	}
	_, _ = s.store.PruneSentEmails(ctx, now.AddDate(0, 0, -30))
}

func backoffFor(attempt int) time.Duration {
	index := attempt - 1
	if index < 0 {
		index = 0
	}
	if index >= len(directBackoff) {
		index = len(directBackoff) - 1
	}
	return directBackoff[index]
}

func (s *Service) deliverRow(ctx context.Context, cfg Config, row *db.EmailQueueRow) error {
	if s.DeliverFunc != nil {
		return s.DeliverFunc(ctx, cfg, row)
	}
	msg := Message{Subject: row.Subject, Body: row.Body}
	if cfg.Mode == ModeDirect {
		return sendDirect(ctx, cfg, row.Recipient, msg)
	}
	providerCfg := cfg
	providerCfg.Recipients = []string{row.Recipient}
	return SendSMTP(ctx, providerCfg, msg)
}
