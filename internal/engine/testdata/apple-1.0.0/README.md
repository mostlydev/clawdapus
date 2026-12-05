Output of Apple's `container` CLI 1.0.0 (commit ee848e3) on macOS 27.2.1
arm64, replayed by the tests so Linux CI covers the parsing.

- `system-version.json`: `container system version --format json`
- `system-status-unregistered.json`: `container system status --format json`
  with the service stopped
