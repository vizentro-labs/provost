# Security policy

## Reporting a vulnerability

Please report security problems privately to **support@vizentro.com**. Do not open a public issue.

Include what you found, how to reproduce it, and the version or commit. We will:
- acknowledge your report within 3 business days;
- tell you whether we accept it, and keep you updated at least every 10 days;
- aim to fix critical issues within 30 days and credit you in the release notes if you wish.

Good-faith research is welcome: test only your own installation or an account we gave you, do not access
other people's data, do not degrade the service, and give us reasonable time to fix before you publish.
We will not take legal action against research that follows these rules.

## Scope

In scope: this repository, the official container image, and, once it launches, the hosted service at its documented address.
Out of scope: social engineering, physical attacks, denial of service, findings that need a compromised
admin account, and third-party services we connect to (your chat tool, your identity provider, your AI provider).

## Supported versions

Security fixes go to the latest release. Older versions are fixed only when we say so in the release notes.

## Reminders for people running Provost

- Set `PROVOST_SECRET_KEY` (it encrypts stored keys and webhook addresses) and keep a backup of it.
- Put Provost behind HTTPS and set `PROVOST_PUBLIC_URL`.
- Leave `PROVOST_ALLOW_PRIVATE_WEBHOOKS` unset in production; it lets webhooks reach private addresses.
- Apply updates promptly.

