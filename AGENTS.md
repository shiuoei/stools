# STools development

- Use Go **1.27.3** and the pinned MyGo version from `go.mod`.
- On this Windows workstation prefer `scripts/stools.ps1`; it pins both the CLI and child Go processes and restores environment variables afterward.
- Read `docs/architecture.md` before structural changes. Keep business logic independent of MyGo under `internal/tool`.
- Compose concrete dependencies in `internal/app`; don't add framework registries or a DI container.
- Native UI state belongs to the main thread. Publish worker results with `Window.Update`, check task identity and window lifetime, and honor context cancellation.
- Keep build-scoped `ui.Element` and `*ui.Context` out of persistent state and workers. Verify APIs against the installed module source.
- Preserve both themes, centralized design tokens, a single accent, and the one-viewport layout. Use native accessibility-aware controls.
- Never log tool input/results or panic payloads, or automatically persist them. User-invoked image save/export/upload actions are explicit exceptions. Settings contain preferences only.
- Screenshot editing belongs to `internal/capture`, OS capture to `internal/screen`, and native windows/integrations to `internal/app`. Region capture must discard pixels outside the accepted selection.
- File grouping belongs to `internal/tool/directory`, platform file operations to `internal/fileops`, and native adapters to `internal/app`. Keep one `files.group` entry; export and clear are auxiliary actions, not separate tools or tabs.
- TCP detection belongs to `internal/tool/portscan`, local TCP tables to `internal/netstate`, and native adapters to `internal/app`. Keep one `network.ports` entry; bound targets, workers and connection rate, distinguish timeout from refusal, and never infer remote process identity from a local PID.
- Execute immutable file previews, never silently overwrite targets, and never recursively delete content created after preview. File paths, plans and results stay in memory. Run recycle-bin calls in the isolated helper process, not the visible window's main thread.
- Keep screenshot snapshots immutable for workers. Share committed points in history and copy on write; do not copy full images for each undo step.
- Run `scripts/stools.ps1 check` for functional changes; use `race` for concurrency changes, `preview` and image inspection for layout changes, and `build` for packaging changes.
- MyGo packaging generates/removes a root `.syso` file. Do not run `build` or `native-smoke` concurrently with root-package `check`, `race`, or `go build`.
- Package with MyGo. Update `mygo.json`, `CHANGELOG.md` and `RELEASES.md` together when changing the application version.
