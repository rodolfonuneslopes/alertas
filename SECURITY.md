# Security

## Reporting a problem

Please report security problems privately, through GitHub's
[private vulnerability reporting](https://github.com/rodolfonuneslopes/alertas/security/advisories/new)
(the "Report a vulnerability" button on the repository's **Security** tab).
Don't open a public issue for them.

Please include what you found, how to reproduce it, and what an attacker could
do with it. This is a personal project maintained in spare time: expect a reply
within a week or two.

## What is worth reporting

- Anything that could expose the Telegram bot token, or the subscribers'
  Telegram chat ids and chosen concelhos (the only personal data stored).
- Ways to make the bot message people who didn't subscribe, or to change
  someone else's subscriptions.
- Ways to make the server send more traffic to IPMA or Telegram than its
  pollers allow.
- Script injection or other problems in the website.

## Supported versions

Only the latest release and `main` get fixes.
