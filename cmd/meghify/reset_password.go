package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

// runResetPassword resets a panel user's password directly against the
// configured database (SQLite or PostgreSQL), invalidating all active sessions
// and pending email reset tokens for that user.
func runResetPassword(args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	emailFlag := fs.String("email", "", "Email address of the account to reset (required)")
	passwordFlag := fs.String("password", "", "New password (or set MEGHIFY_NEW_PASSWORD, or enter via stdin)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	email := strings.TrimSpace(strings.ToLower(*emailFlag))
	if email == "" {
		return errors.New("usage: meghify reset-password --email user@example.com [--password '...']")
	}

	newPassword := *passwordFlag
	if newPassword == "" {
		newPassword = os.Getenv("MEGHIFY_NEW_PASSWORD")
	}
	if newPassword == "" {
		fmt.Fprint(os.Stderr, "Enter new password: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("read password: %w", err)
		}
		newPassword = strings.TrimRight(line, "\r\n")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	minLen := cfg.PasswordMinLen
	if minLen <= 0 {
		minLen = 8
	}
	if len(newPassword) < minLen {
		return fmt.Errorf("password must be at least %d characters", minLen)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	handle, err := db.Open(cfg)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = handle.Close() }()
	store := db.OpenStore(handle)

	user, err := store.Users.UserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return fmt.Errorf("no user found with email %q", email)
		}
		return err
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := store.Users.UpdateUserPassword(ctx, user.ID, hash); err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	_ = store.Users.InvalidateUserPasswordResets(ctx, user.ID)
	if err := store.Users.DeleteSessionsByUser(ctx, user.ID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	fmt.Printf("Password updated for %s (%s). All previous sessions were signed out.\n", user.Email, user.Role)
	return nil
}
