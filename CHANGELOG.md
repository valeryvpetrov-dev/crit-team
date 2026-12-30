# Crit Team changes

## 0.25.1-team.24

- Ask a configured agent about one saved Story comment or private code request. The review can close immediately. The local service returns the next round to Inbox when the reply is ready. The original workflow key remains valid until Finish. Try two questions in the [browser demo](https://valeryvpetrov-dev.github.io/crit-team/).
- Preserve accepted answers across rounds. Review a proposed correction next to the original when a change invalidates a claim.
- Switch between English and Russian in Inbox and review settings.

## 0.25.1-team.23

Try four fictional reviews in your browser without installing Crit Team. The demo includes Inbox, guided chapters, inline comments, reactions, plugin controls and simulated review delivery. Installed reviews and plugin settings keep working as before.

## 0.25.1-team.22

Restart Inbox after upgrading. Existing reviews keep running under their previous rules. Provider settings survive the update, but AI access now requires a grant for each clone.

- Inspect data access with `crit-team privacy`. Grant foreground and background access separately. [Privacy guide](PRIVACY.md)
- See declared plugin access before enabling a package. Require OS isolation for compatible executable plugins on macOS and Linux. [Isolation guide](plugins/ISOLATION.md)
- Review assigned or watched Forgejo PRs in Inbox. Preview comments, linked replies and decisions before publishing. [Forgejo setup](plugins/forgejo/README.md)
- Check provider traffic and isolation against local fixtures in automated tests.

## 0.25.1-team.21

On .20 or earlier, follow the first upgrade instructions in the README. You can leave active reviews open.

- Build the latest stable source tag with `crit-team update`.
- Update official plugins and managed agent skills while keeping local changes.
- Run `crit-team update --check` to see release notes in Inbox without installing.
- Restore the previous installation with `crit-team rollback`. Reviews and comments stay in place.

## 0.25.1-team.20

- Read the guides, plugin catalog and Inbox help in English.
