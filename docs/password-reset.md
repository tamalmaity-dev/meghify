# Password Reset & Recovery

Meghify stores only a **one-way password hash** (never plaintext), so an existing password can never be displayed in **Settings → Account**. If a user forgets their password, use either the **email reset link** flow or the **CLI `reset-password` command** over SSH.

---

## Option 1: Reset via Email ("Forgot password?")

### Prerequisites
- Email delivery must be enabled and configured under **Settings → Email** (either SMTP provider mode or direct MX mode).
- The user's account must match the email address entered.

### How it works
1. On the **Sign in** screen (`/login`), click **Forgot password?**.
2. Enter your account email and click **Send reset link**.
3. Meghify calls `POST /api/auth/forgot-password`:
   - Generates a cryptographically random 32-byte token.
   - Stores only its **SHA-256 hash** in the `password_resets` table with a **30-minute expiry**.
   - Invalidates any previous unused reset tokens for that user.
   - Emails a single-use link pointing to:
     ```
     https://<your-panel-domain>/login?reset_token=<token>
     ```
   - Always returns the same generic `200 OK` message so attackers cannot check which email addresses exist.
4. Open the link from the email, enter and confirm a new password (at least 8 characters), and click **Update password**.
5. Meghify consumes the token (`POST /api/auth/reset-password`), updates the password hash, marks the token as used, and **signs out all active sessions** for that account.

---

## Option 2: Reset via CLI (SSH / Server Access)

Use this method if you are locked out, email is not configured, or you cannot receive email. It works with **both SQLite and PostgreSQL**.

### Interactive prompt (recommended)
```bash
meghify reset-password --email admin@example.com
```
You will be prompted to enter the new password.

### Passing via flag or environment variable
```bash
# Via environment variable (avoids saving the password in shell history with leading space)
MEGHIFY_NEW_PASSWORD="YourNewStrongPassword!" meghify reset-password --email admin@example.com

# Or via flag
meghify reset-password --email admin@example.com --password "YourNewStrongPassword!"
```

### What it does
- Reads the active panel config (`DATA_DIR`, `DB_DSN` / `DATABASE_URL`, `database.json`).
- Updates the user's password hash in the database.
- Invalidates any pending email reset tokens for that account.
- **Revokes all existing sessions** so anyone signed in with the old password is immediately logged out.
- No restart of the Meghify panel is required.

> **Docker installs:** run the command inside the running container:
> ```bash
> docker exec -it meghify /meghify reset-password --email admin@example.com
> ```

---

## Security Notes
- **No plaintext storage:** Passwords are hashed one-way and cannot be recovered or shown in the UI.
- **Hashed, single-use tokens:** Reset links are stored only as SHA-256 hashes, expire after **30 minutes**, and are invalidated immediately after use or when a newer reset is requested.
- **No email enumeration:** `POST /api/auth/forgot-password` returns the exact same response whether or not the email exists.
- **Session revocation:** Both email resets and CLI resets revoke all existing sessions for that account.
- **Audit logging:** Email reset requests (`auth.password_reset.request`) and completions (`auth.password_reset.complete`) are recorded in the audit log.
- **Two-factor auth (2FA):** Resetting a password does **not** disable 2FA on the account.

---

## Troubleshooting

| Issue | Solution |
|---|---|
| Reset email never arrives | Check **Settings → Email** is enabled and test sending a test email. Check spam/junk folder. Otherwise use `meghify reset-password` over SSH. |
| "This reset link is invalid or has expired" | Links expire after 30 minutes and can only be used once. Request a new link from `/login`. |
| Reset link uses `http://` or wrong host | Set your panel's **Instance domain URL** under **Settings → General** (or `PANEL_PUBLIC_URL`). |
| CLI says `no user found with email` | Check exact email spelling (stored lowercase). |
