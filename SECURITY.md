# Security

## Report a problem privately

For a Crit Team issue, use **Report a vulnerability** on the [fork's Security page](https://github.com/valeryvpetrov-dev/crit-team/security) if available. Otherwise, ask the maintainer for a private channel without including details in public. Include the version, operating system, affected plugin and a minimal example with synthetic data. Omit real code, access keys, credentials and profile files.

For issues affecting unmodified upstream Crit, follow [upstream's reporting policy](https://github.com/tomasz-tomczyk/crit/security/policy). Its contact is security@crit.md.

## Before reviewing confidential code

- Install from a trusted checkout. Builds and updates run source code with your account's permissions. Check a custom mirror before using it.
- Use your own OS account. Keep the local listener private. A review or Inbox URL can authorize access. Keep it out of tickets, recordings, shell transcripts and shared logs. Stop the affected listener if you expose a link. Revoke exposed provider credentials at their issuer.
- Run `crit-team privacy` in the project. Restart older processes before relying on current controls. Read [what leaves your computer](PRIVACY.md), including the boundaries for agents and hooks.
- Inspect plugins before enabling them. A declaration describes expected use. A command normally runs with your permissions, and a browser plugin can access the review page. Require [OS isolation](plugins/ISOLATION.md) for compatible local handlers. Avoid running untrusted plugins.
- Use a separate, least-privileged token per service. Keep credentials out of arguments and repository files. A process started from a shell may inherit its environment.
- Treat code, comments, model output and generated instructions as untrusted input. Check the target account, revision and complete preview before sending feedback. Check the remote review before retrying an uncertain submission.
