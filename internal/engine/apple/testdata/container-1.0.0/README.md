Output of Apple's `container` CLI 1.0.0 (commit ee848e3) on macOS 27.2.1
arm64, replayed by the tests so Linux CI covers the parsing. The home
directory is replaced with `/Users/USER`.

- `image-inspect-pulled.json`: `container image inspect alpine:3.22` after
  `container image pull --platform linux/arm64 alpine:3.22`
- `image-inspect-built.json`: `container image inspect` of an image built
  with `container build --platform linux/arm64` from a Dockerfile with two
  `LABEL`s and a `COPY`
- `image-inspect-amd64-only.json`: `container image inspect amd64/alpine:3.22`
  after pulling it with no platform given; its second variant is an
  attestation manifest with platform `unknown/unknown`
- `system-status-running.json`: `container system status --format json` with
  the service running
- `image-list.json`: `container image list --format json`, cut down to five
  images, after `container image tag alpine:3.22 claw-s3b-probe:latest` and
  `container image tag claw-s3b-probe:latest claw-s3b-probe:v1.2.3`. The two
  tags share the ID of `alpine:3.22` and are stored under
  `docker.io/library/`; the locally built image keeps its short name (its
  config is trimmed here)
