# Security policy

## Reporting a vulnerability

Please report security problems privately, not in a public issue, pull request
or discussion.

- **Preferred:** GitHub's private vulnerability reporting, with the "Report a
  vulnerability" button on the repository's
  [Security tab](https://github.com/panniercms/pannier/security).
- **Or by email:** security@panniercms.com.

Include what you found, how to reproduce it (a minimal schema, request or
steps), the version or commit you tested, and the impact you expect. If you
have a fix in mind, describe it in the report rather than opening a public pull
request.

## What happens next

- We acknowledge your report within 3 working days.
- We confirm the problem, decide its severity and keep you updated as we work
  on a fix, at least every 7 days.
- We publish a fixed release and a GitHub security advisory, and credit you in
  it unless you'd rather not be named.
- Please give us up to 90 days to release a fix before you disclose the problem
  publicly. We will agree a date with you, usually sooner.

## Supported versions

Pannier is in beta (0.x). Security fixes go into the latest 0.x release only;
upgrade to it to receive them.

| Version | Supported |
| --- | --- |
| latest 0.x | yes |
| older | no |

## Scope

In scope: the Pannier module (`github.com/panniercms/pannier`), its admin, the
`pannier-new` installer and the starters in this repository.

Out of scope: problems in Laravel Go or other dependencies (report those to
their maintainers; tell us too if Pannier is affected), sites built with
Pannier whose own code causes the problem, and findings that need control of
the server, or an account whose role already allows the action.

How Pannier handles accounts, cryptography, the admin's
Content-Security-Policy, forms and webhooks is described in
[docs/security/](docs/security/).
