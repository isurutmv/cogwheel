# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately, through GitHub: on the repository's
**Security** tab, choose **Report a vulnerability**. Don't open a public issue.

Include what you found, how to reproduce it and what it lets an attacker do. You
will get an answer within a week; fixes for confirmed issues are released as
soon as they are ready, with credit to you unless you'd rather not.

## Supported versions

| Version | Security fixes |
|---|---|
| 1.x (latest minor) | yes |
| earlier pre-1.0 versions | no |

Security fixes go into the latest minor release of the current major version.

## What the framework protects against

[docs/security.md](docs/security.md) describes what Cogwheel does by default
(CSRF, sessions, password hashing, escaping, redirects, request limits...) and
what remains the application's job.
