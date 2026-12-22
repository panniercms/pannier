# Mail

Pannier sends email for your site: test emails, invitations, password resets, form
notifications and confirmations. This page explains how to set it up, for site owners and for the people
who run the server. The decisions behind it are in
[ADR 0035](adr/0035-mail-settings-and-delivery.md).

## Set it up in the admin

Open **Mail** under **Settings** in the navigation rail. You need a role with the **Mail** permission;
administrators have it. Editors and other roles do not, even with access to every collection,
because these settings decide where every email of the site goes.

1. **Send through**: choose **SMTP**, **Resend**, **Amazon SES**, **Postmark** or
   **Mailgun** (or an application mailer your developers offer).
   - **SMTP** works with almost any provider: your hosting company, your company's mail
     server, Microsoft 365, Gmail, Postmark, Mailgun, SendGrid, Brevo, Amazon SES. Their help
     pages give you the host, port and sign-in to use.
   - **Resend** needs only an API key. Create one with permission to send in the Resend
     dashboard, and verify your sending domain there.
   - **Amazon SES** takes the region (such as `eu-west-1`), an access key ID and its secret,
     and an optional configuration set. Leave the keys empty to sign with the server's own
     AWS settings (`AWS_ACCESS_KEY_ID`, an IAM role). Laravel Go signs each request.
   - **Postmark** takes the server's API token, and a message stream (`outbound` when empty).
   - **Mailgun** takes a sending API key, the sending domain set up at Mailgun
     (`mg.example.com`) and the region, US or EU. The endpoints are fixed in Pannier; the
     admin never takes a URL.
   - **Application mailer** appears when the site's code lists mailers in
     `Config.Mail.Offer`; it has no settings here.
2. For SMTP, fill in:

   | Field | What to enter |
   | --- | --- |
   | Host | The server's name, such as `smtp.example.com`. Not an IP address: the certificate is checked against this name. |
   | Port | Usually 587 with STARTTLS, or 465 with TLS. Only 25, 465, 587 and 2525 can be typed here. |
   | Encryption | **STARTTLS** (port 587), **TLS** (port 465) or **None** (a relay on the same server only). |
   | Sign-in method | **Automatic** picks the best one the server offers. |
   | Username, password | Your mailbox or SMTP account. Many providers need an *app password* rather than your normal password. |
   | Name given to the server | Leave it empty; Pannier uses your site's host name. |

3. **Sender**: the address and name emails come from. Use an address on a domain your mail
   provider is allowed to send for, or mailbox providers will reject or hide your email.
   **Always send from this address** (on by default) makes every email use it; replies
   still go where each email says. **Default Reply-To** is where replies go when an email
   names nowhere else.
4. **Save**, then **Send test email**. The test uses the values in the form, saved or not, so
   you can try before saving.

The password or API key is stored encrypted, and the page never shows it again: it says when
it was saved and by whom (and the last four characters of an API key). Leave the field empty
to keep it, type a new one to replace it, or press **Remove**.

### Reading the test result

Each step shows a ✓ or a ✗:

```
✓ Connected to smtp.example.com (203.0.113.10:587)
✓ Started TLS 1.3; the certificate is valid until 1 Mar 2027
✗ Signing in was refused
  535 5.7.8 Authentication failed
  The username or password is wrong. Some providers need an app password instead of
  the account password.
```

| What it says | What to try |
| --- | --- |
| The server did not answer on this port | Check the host and port. Many hosting companies and clouds block outgoing mail ports (25, 465, 587): try port 2525, or Resend. |
| The certificate is not valid | Use the host name your provider gives, not an IP address. |
| The server does not offer encryption on this port | Try TLS on port 465. |
| The username or password is wrong | Check them; create an app password if your provider uses them. |
| The server will not send from this address | Verify the address or domain with your provider, or use one it allows. |
| The API key is wrong | Create a new key with permission to send. |
| The provider refused the sender | Verify your domain with the provider. |

**Show the conversation** shows what the server and Pannier wrote, with passwords hidden. It is
shown once and never stored; send it to your provider's support if you need help. Each user
may send ten test emails an hour. Each test is recorded in Activity (without the recipient's
address).

### When mail is not set up

Until a connection is chosen, Pannier sends no email. On your own computer (`APP_ENV=local`)
emails are written to the log instead, so development needs nothing. Anywhere else nothing is
sent, and the home page and `pannier:doctor` say so. Pannier never writes emails to the log on a
live site, because they can hold what visitors typed into a form.

## Set it up with environment variables

If you run the server, you can set any field in the environment instead. A field set there
shows as locked in the admin, with the variable's name, and cannot be changed from the admin.
This suits sites run from one configuration, or a password kept in a secret manager.

| Field | Variable |
| --- | --- |
| Send through (`smtp` or `resend`) | `PANNIER_MAIL_CONNECTION` (SMTP when only `MAIL_HOST` is set) |
| Host, port, username, password | `MAIL_HOST`, `MAIL_PORT`, `MAIL_USERNAME`, `MAIL_PASSWORD` |
| Name given to the server | `MAIL_EHLO_DOMAIN` |
| Encryption | `MAIL_ENCRYPTION` (`starttls`, `tls` or `none`); `MAIL_SCHEME=smtp` or `smtps` from Laravel configurations works too |
| Resend API key | `RESEND_API_KEY` |
| From address and name | `MAIL_FROM_ADDRESS`, `MAIL_FROM_NAME` |
| Always send from this address | `PANNIER_MAIL_FORCE_FROM` (`true` or `false`) |
| A private certificate authority | `MAIL_CA_FILE`, a PEM file (environment only) |
| Allow private and local hosts from the admin | `PANNIER_MAIL_PRIVATE_HOSTS=allow` (environment only) |

A host on your own network or this server (`localhost`, `10.0.0.5`, a name that resolves to
one) is refused when typed in the admin, so an admin account cannot probe your network.
Set `MAIL_HOST` in the environment to use one, or `PANNIER_MAIL_PRIVATE_HOSTS=allow`. Cloud
metadata and credential addresses are always refused, and the same rules as the
webhooks' address guard apply ([docs/security/webhooks.md](security/webhooks.md#server-side-request-forgery)). A port other than 25, 465, 587 or 2525 needs
`MAIL_PORT`.

### Which mailer

`MAIL_MAILER` (Laravel Go's) picks who decides:

| `MAIL_MAILER` | Who decides |
| --- | --- |
| `pannier` (the reference app's default) | The Mail tool, with the fields above locked by the environment |
| `smtp` | The environment only, through Pannier's SMTP transport and the variables above |
| `resend`, `ses`, `failover`, `log`, or your application's own | Your application's code and environment. The Mail tool is read-only and says which mailer is used; the test email still works |

With `MAIL_MAILER=log`, Laravel Go's default while nothing is set up, emails are written to
the server's log and **nobody receives them**. The Mail tool says so as a warning, not as a
working connection, and points to `MAIL_MAILER=pannier`. Each email is still in the email
log, as *Logged, not delivered*, so the Log tab shows what the site would have sent.

## The email log

The Mail tool's **Log** tab lists every email the `pannier` mailer handled (and those of any
transport wrapped with `mailer.Logged`, and of the `log` mailer), newest first, with filters kept in the address:
status, dates, recipient and kind of email. A row says who it went to, the sender, the
subject (cut at 200 characters), the kind (`pannier.SubmissionNotification`,
`pannier.ConfirmationEmail`, `pannier.TestEmail` or your application's mailable), the
connection, the number of attempts, the provider's message ID and the last error.

| Status | Meaning |
| --- | --- |
| Sent | The server or the provider accepted it |
| Logged, not delivered | Written to the server's log instead of being sent (the `log` mailer, or no connection on your own computer); no one received it, and it is not a `MailSent` |
| Trying again | It failed and the queue will try again |
| Failed | It failed for good: a permanent refusal, the last try, or the one try of the `sync` queue |
| Not sent | Mail was not set up |

The log keeps **no body**: form notifications carry answers, which belong only with their
submission, under its retention and erasure. So **Send again** works for Pannier's own
emails, which can be made again (a form's notification or confirmation, through its
delivery row, and a test email); an application's email shows its error and no button.
**Delete** needs the Mail permission's delete, and is recorded as `mail.log_deleted` with
the count and the IDs; **Send again** is recorded as `mail.resent`, never with the address.
Rows go after 30 days
(`Config.Mail.LogRetention`), every day at 03:40 or with `pannier:mail prune`, recorded as
`mail.log_pruned` with the count. Recipients are personal data: **Find a person** in the
Submissions tool counts, exports and erases a person's rows ([forms.md](forms.md#find-a-person)).
The home page tells people with the Mail permission when emails failed in the last 24 hours.

A failure inside a queue job that will try again is *Trying again*; a `queue.JobFailed`
listener (for any job that sent mail) and Pannier's jobs' `Failed` method, which also runs on
the `sync` queue, turn it into *Failed*.

### The sending cap

`Config.Mail.MaxPerHour` (500 by default; negative turns it off) caps the site's email per
hour, counted for every server together in the rate-limit store (`CACHE_STORE`). Over it,
nothing is sent: a queued email is released until the next hour, as Laravel Go does for a
rate limit. Each release counts as one of the job's tries, so Pannier's own emails (five
tries) wait several hours at most, and email your application queues with `mail.Queue`
(three tries) can fail rather than wait. An email sent outside a queue job over the cap
fails at once.

## A backup connection

The **Backup connection** tab takes a second connection, of any kind the main one can be
(SMTP, Resend, Amazon SES, Postmark, Mailgun or an application mailer). The `pannier` mailer
tries the main connection first and, on any error unless the send was cancelled, the
backup, with a warning in the application log naming both. The email log records which one
sent it (`primary:smtp`, `backup:postmark`). When both fail, the error holds both, and it is
permanent only when both are, so the queue tries again unless both refused for good, as
Laravel Go's own `failover` mailer does. A main connection whose saved secret cannot be read
is skipped for the backup.

The backup is used only while a main connection exists, and no environment variable sets
any of its fields. Its host may be a private address only with
`PANNIER_MAIL_PRIVATE_HOSTS=allow` (`MAIL_HOST` allows it for the main connection only). Its
secret is encrypted like the main one, and **Send a test email through the backup** tries
it with the form's values. An operator who sets mail up only in the environment can use
Laravel Go's failover instead (`MAIL_MAILER=failover`).

## Alerts

The **Alerts** tab decides who hears about mail going wrong. An alert has a cause:

| Cause | When |
| --- | --- |
| Emails failed | An email failed for good (a permanent refusal, its last try) |
| The main connection failed and the backup took over | The backup sent an email the main connection could not |
| The saved password or API key cannot be read | After a restore under another key, or a lost key |
| Emails not sent because mail is not set up | In production only |
| The limit of emails an hour was reached | `Config.Mail.MaxPerHour` |

The first failure of a cause after a success raises an alert at once. Then at most one an
hour, carrying the count since the last; and one "sending works again" message when an
email goes through again (through the main connection, for the causes about it).

Alerts go out three ways, none of which can loop:

- **In the admin, always.** An email that failed for good is the `mail.failed` notification
  and the home page's count; the backup taking over and the sending cap are `mail.alert`
  notifications; mail not set up and an unreadable secret are the home page's warning. The
  Alerts tab lists each cause, open or resolved, and its count is on the tab.
- **By email, only through the other connection.** An alert about the main connection goes
  through the backup, and one about the backup through the main connection. With no backup,
  or when both failed, no alert email is sent: it would go through the connection that is
  failing. Alert emails go to everyone who may change the mail settings, in their own
  language, and to the **Alert addresses** (at most 10, in the site's language), one email
  per language with the others in Bcc. They are in the email log as `pannier.MailAlert`; their
  own failure is logged and never raises an alert. **Send alert emails** turns them off.
  None is sent about the sending cap, since it would wait behind the cap itself.
- **A webhook** (optional): an `https://` address that receives `{"text": "…"}`, the message
  Slack, Mattermost and Rocket.Chat incoming webhooks accept. The address holds a token, so it
  is saved encrypted like a password and never shown again. It must be public: checked when
  saved and again, after resolving, when connecting (`PANNIER_MAIL_PRIVATE_HOSTS=allow` lets a
  private one through for development; cloud metadata addresses never). Redirects are not
  followed and the answer is not read. A webhook that fails is logged and raises nothing.
  This is not one of the site's webhooks ([webhooks.md](webhooks.md)), which an application
  can subscribe to `mail.failed` for its own paging.

The alerts' state is in `pannier_mail_alerts`, so every server throttles alike.

## The Domain check

The **Domain check** tab reads the From address's domain in DNS, with this server's own
resolver, and sends it to no one else. Each result is a sentence and the record as found:

- **SPF**: the `v=spf1` TXT record. None, more than one, more than 10 DNS lookups (counted
  through `include` and `redirect`, as RFC 7208 does) or `+all` is a problem. For Resend,
  SES, Postmark and Mailgun it notes whether the provider's include is there, which matters
  only with a custom return path.
- **DKIM**: the key at `<selector>._domainkey.<domain>`. Resend's selector is fixed
  (`resend`); for SMTP and the other providers, type the selector they gave you (saved with
  the settings). A missing, empty (revoked) or unreadable key is a problem.
- **DMARC**: the `_dmarc` record, or the parent domain's for a subdomain. None, or the policy
  `none`, is worth fixing; more than one, or no valid policy, is a problem.

Large mailbox providers expect SPF or DKIM aligned with the From domain, and DMARC from bulk
senders. Pannier signs nothing itself. `pannier:doctor --network` runs the same check and
reports problems as warnings.

## Commands

```shell
go run . pannier:mail status                  # which mailer and connection, and what the environment sets
go run . pannier:mail test --to you@example.com   # the same steps and conversation as the admin
go run . pannier:mail prune                   # delete email log rows past their retention
go run . pannier:reencrypt                    # after changing APP_KEY: move the saved secret to the new key
go run . pannier:doctor                       # includes the mail checks
go run . pannier:doctor --network             # also reads the From domain's SPF, DKIM and DMARC records
```

## Keys and backups

The passwords and API keys of both connections and the alert webhook's address are
encrypted with `APP_KEY`. If you change the key, put the old one
in `APP_PREVIOUS_KEYS` so the secret stays readable, run `pannier:reencrypt`, then remove the
old key. `pannier:doctor` warns while a secret still needs it.

Backups hold the secret encrypted, never the key. Restoring a backup on a server with another
key loses only the mail secret: the Mail page asks for it again, and no email is sent until
it is entered. Keep backups and the key apart.

## Retries

Pannier's own emails are sent by queue jobs that try five times, 1 minute, 5 minutes, 30
minutes and 2 hours apart, and stop at once when the server refuses for good (a 5xx reply, a
bad certificate, mail not set up). Email your application queues with Laravel Go's
`mail.Queue` keeps Laravel Go's three tries over about 70 seconds; Laravel Go does not let
that change, so an application that wants longer retries sends from its own job with
`mail.Send`. Run a queue worker in production (`QUEUE_CONNECTION=database` or `redis`);
`pannier:doctor` warns about `sync`.

The emails that carry a link, invitations and password reset links
([ADR 0038](adr/0038-accounts.md)), are the exception: they are queued with `mail.Queue`,
which renders them at once and encrypts them with `APP_KEY` in the queue, because the
link's secret is stored only as a hash and must not sit in a plain job. They get Laravel
Go's three tries; an administrator can re-send an invitation, and a reset link lives 60
minutes anyway. "Your password was changed", "Your email address was changed" and "Your
account was deactivated" carry no secret and are Pannier jobs with the five tries above.
Each account email is a view under the `pannier` namespace (`mails.invitation`,
`mails.reset-password`, `mails.password-changed`, `mails.email-changed`,
`mails.deactivated`), written in the recipient's admin language, which an application may
override with `vendor:publish`.

Failed jobs can hold an address from a server's error message. Prune Laravel Go's
`failed_jobs` table regularly.

## Languages

An email is written in Laravel Go's current language
([localisation.md](localisation.md#the-current-language)), and keeps it in the queue: an
email queued with `mail.Queue`, or sent by a job, is built in the language it was queued or
dispatched in, and `mail.To(guest).Locale("el")` chooses another while it is built. So a
mail view's `str`, `menu`, `form`, `localdate` and `localroute`, and Laravel Go's own words
and `<html lang>` in its layout, are in the guest's language without passing it to each
call; on a site with locales, an email sent while a page renders is in the page's language.
A form's confirmation is built in the submission's language. Pannier's emails to editors
(submissions, alerts, account emails) write their text in each recipient's admin language
instead.

## For developers

Pannier's SMTP transport works without the admin, in your own `bootstrap/app.go`:

```go
Mailers: map[string]mail.Transport{
	"smtp": &mailer.SMTP{
		Host: env.String("MAIL_HOST", ""), Port: 587,
		Encryption: mailer.StartTLS,
		Username:   env.String("MAIL_USERNAME", ""),
		Password:   mailer.NewSecret(env.String("MAIL_PASSWORD", "")),
	},
},
```

An application's own mailer with the same name as Pannier's (`pannier`, `smtp`) wins. Email
sent with `mail.Use("other")` bypasses the Mail tool and its sender rules. `mailer.SMTPError`
says where a send failed (`Stage`), the server's reply (`Code`, `Enhanced`, `Message`) and
whether trying again can help (`Permanent`). `mailer.Secret` prints `[hidden]` and refuses
to be encoded as JSON.

`mailer.Postmark` and `mailer.Mailgun` work the same way, in code, with a token or key,
and return Laravel Go's `mail.RejectedError`, so a 4xx answer other than 408, 409 and 429
fails at once and the rest are tried again.

To keep a custom transport in code and still let the admin switch between it and SMTP:

```go
cfg := pannier.Config{Mail: pannier.MailConfig{Offer: []string{"postal"}}}
// Options.Mailers: map[string]mail.Transport{"postal": &postal.Transport{…}}
```

To put any transport's emails in the log, with the sending cap: `mailer.Logged("postal",
t)`. Don't wrap a mailer you also list in `Offer`: the pannier mailer logs it already.

### Events and the local API

`pannier.MailSent{ID, Mailable, Connection, ProviderID}` and
`pannier.MailFailed{ID, Mailable, Connection, Err, Final}` are dispatched after each send
or failed try, with the log row's ID; `Err` is a `*pannier.MailError` holding a reason code
(`not_set_up`, `sign_in_refused`, `refused`, `unreachable`, `certificate`, `rejected`,
`cap`, `other`). They never carry an address or a subject: read the row if you need them.

```go
st, err := pannier.From(r).Mail().Status(r)                      // as the signed-in user
res, err := g.System("Health").Mail().Test(ctx, "ops@example.com")
page, err := g.As(p).Mail().Log().Status(pannier.MailLogFailed).Recipient("ada@example.com").Get(ctx)
```

Each checks the Mail permission as the admin does (read; update for a test). There is no
REST endpoint for mail settings.

Not yet (ADR 0035, phase 3): a backup connection, failure alerts and the domain check.
