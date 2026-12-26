# Release

Follow the [release runbook](release/runbook.md) for source verification, candidate checks, confirmation and recovery.

For v0.4.3 → v0.5.0, check the [migration notice](releases/v0.5.0/NOTICE.md)
and [supported formats](migration.md) against the staged archives before confirmation.
Availability requires matching remote refs for all three modules.

## Evaly module publication

Through v0.4.0 only the root module was published. The first nested tags
appeared in v0.4.1. For the current three modules the tag names are
`vX.Y.Z`, `contracttest/vX.Y.Z` and `integrations/recipes/vX.Y.Z`.
Use `make modules` to check the full inventory for each version.

Remote main receives the selected source with development replacements.
All tags point to the prepared candidate, whose internal requirements use
the release version without replacements.
