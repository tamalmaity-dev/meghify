# Email notifications

Settings → **Email** (administrator). When enabled, Meghify emails
deployment results, resource-guard stops and critical malware-scan
findings to the recipients you configure, sent through **your own SMTP
server**.

## The one thing to understand first

Your email address alone is not enough to send mail — it is only the
*destination*. Sending requires an SMTP account (the “post office” that
actually delivers the message), exactly like an email app needs a mail
server configured. The **Mail provider** preset fills in the server
details for Gmail and Outlook/Microsoft 365; for anything else
(Brevo, Amazon SES, your domain's mail hosting…) choose **Custom** and
copy the host/port/encryption from that provider.

## Setup with Gmail (easiest, uses your own email to send to yourself)

1. On your Google account, turn on **2-Step Verification**
   (myaccount.google.com → Security).
2. Create an **App Password**: myaccount.google.com/apppasswords →
   name it `Meghify` → copy the 16-character password. Your normal
   Gmail password will **not** work for SMTP.
3. In Meghify → Settings → Email:
   - Provider preset: **Gmail** (fills `smtp.gmail.com`, port `587`, STARTTLS)
   - Username: your full Gmail address
   - Password: the app password from step 2
   - Sender address: your Gmail address (Gmail requires this match)
   - **Send notifications to:** your Gmail address (or any other inbox)
4. Turn notifications on, tick the events you want, **Save**, then
   **Send test email** and check your inbox (look in Spam on first try).

## Setup with Outlook / Microsoft 365

Preset **Outlook / Microsoft 365** fills `smtp.office365.com`, port
`587`, STARTTLS. Username and sender are your Microsoft address; with
two-step verification enabled, use an app password
(account.microsoft.com → Security) instead of your account password.

## Setup with a custom provider

Choose **Custom** and enter the provider's documented SMTP host, port
and encryption (commonly `587 + STARTTLS` or `465 + TLS`), your SMTP
username/password, and a sender address the provider lets you send
from (many require a verified domain/address). Free tiers such as
Brevo or Amazon SES work well. Avoid port `25` on VPS providers that
block outbound SMTP — `587`/`465` are rarely blocked.

## Events

| Toggle | Sent when |
|---|---|
| Deployment succeeded | A deployment finishes successfully |
| Deployment failed | A deployment fails or times out (error included) |
| Resource guard stops | The guard stops a workload for sustained pressure |
| Malware scan findings | A scan reports critical or high findings |

## Direct sending (built-in sender, no provider account)

Settings → Email → **Sending method: “Directly from this server”** needs
no SMTP provider account or password. Meghify acts as a small mail
sender itself: it looks up each recipient domain's MX records, delivers
over port 25 (opportunistic STARTTLS), and DKIM-signs every message.
Delivery is queued per recipient with exponential-backoff retries.

Requirements — read these first:

- **A domain you control DNS for.** The sender address must be
  `@your-domain` (it cannot be `@gmail.com` — only Google can prove
  that domain). Set **Sending domain** to it.
- **Publish two DNS records** generated in the panel: the DKIM TXT
  record (`<selector>._domainkey.<domain>`) from **Generate DKIM key**,
  and an SPF TXT record at the domain (`v=spf1 ip4:<server-ip> -all`).
  The panel shows both with copy buttons; the private key never leaves
  the server (stored sealed).
- **Outbound port 25 open** on the VPS. Many providers block it by
  default — if the test email fails to connect, ask your provider to
  unblock it or use provider mode instead.
- **Reputation takes time.** A fresh domain/IP sending directly often
  lands in Spam until receivers learn to trust it. Provider mode
  (Gmail/SES/…) usually delivers to the inbox immediately.

If any of that is a blocker, provider mode above is the pragmatic
choice — direct mode is for operators who own their domain and want
zero external accounts.

## Notes & limits

- Plain-text email only. Sending failures are logged in the panel log
  and never break the operation being reported.
- The SMTP password is stored sealed (like other panel secrets) and is
  never returned by the API; leave the password field blank on save to
  keep the stored one, or tick *Remove the saved password* to clear it.
- Deliverability is your provider's domain reputation: a fresh custom
  domain without SPF/DKIM typically lands in Spam. Gmail-to-Gmail
  usually delivers straight to the inbox.
