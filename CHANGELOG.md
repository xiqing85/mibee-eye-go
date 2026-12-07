# Changelog

Notable changes to MiBee Eye (Go implementation) are documented here.

> **Release cadence** — minor versions (x.y.0, capability packages) are
> synchronized with the Rust implementation
> ([mibee-eye-rs](https://github.com/xiqing85/mibee-eye-rs)): same
> version number, same day, cross-linked notes. Patch versions (fixes
> only) are independent — either repo may publish its own patch number.
> Released synchronized minors: v0.3.0 (GB/T 28181-2022 device-role
> coverage), v0.4.0 (substream, rotation, browser-hardened web UI).


## [Unreleased]

### Security

- **Dependency refresh (eye-go#1)**: `gb28181-go` v0.16.0 → v0.16.2,
  OpenTelemetry v1.48.0, gRPC v1.85.0, `x/net` v0.63.0,
  `gorilla/websocket` v1.5.4-0.20240701034025, and
  `toolchain go1.26.11`. `govulncheck ./...` now reports no reachable
  vulnerabilities; `make vulncheck` runs the same scan locally.

### Added

- **GB28181 transport parity package** (gb28181-go v0.12.0, onvif-go v2.5.0):
  catalog/record answers paginate over multiple MESSAGEs (A.2.6.1/4),
  negotiated REGISTER expiry, CANCEL handling, platform-silence
  detection and honest Subscription-State arrive automatically; new
  config keys `transport: tcp-out|tls|tls-listen` (SIPS transports,
  `tls-listen` validated to require the cert/key pair), `tls_ca_file`
  / `tls_cert_file` / `tls_key_file` / `tls_insecure_skip_verify`,
  `multicast_ttl`, `extra_channels` (multi-channel catalog) and
  `max_sip_message_size`; VideoParamOpt ConfigDownload strings pass
  through.
- **OTLP call-chain span export** (SPEC v1 §3.3 + appendix A #37): new
  `observability.otlp_endpoint` config key (default empty = noop tracer,
  zero cost). When set, spans export for HTTP requests (W3C traceparent
  adopted, trace ids surfaced in `/api/requests` entries), RTSP
  sessions, and AI inference to external collectors; unreachable
  collectors fail open.
- **`/metrics` parity** (appendix A #38): system/process resource gauges
  (CPU, memory, FDs, NIC counters) mirror the JSON summary onto the
  scrape surface; GB28181 lifecycle counters wired through the library's
  `metrics.Hooks` seam (REGISTER attempts/ok/fail, keepalive failures,
  INVITE sessions, PS egress); RTSP accepted-session and per-action ONVIF
  request counters (previously exported-but-dead).
- The metrics poll loop now runs even when the dedicated :9100 listener
  is disabled — the web-port `/metrics` handler serves the same
  collector.

## [0.5.0] — 2026-09-29

Synchronized minor release with [mibee-eye-rs](https://github.com/xiqing85/mibee-eye-rs/releases/tag/v0.5.0) and [mibee-eye-notebook](https://github.com/xiqing85/mibee-eye-notebook/releases/tag/v0.5.0) (same version, same day).

### Added

- **ONVIF capability adoption** (onvif-go v2.3.0): the Media2
  (ver20/tr2) service face at `/onvif/media2_service` (Profile-T entry
  path, GetServices advertisement behind `onvif.media2_enabled`,
  default on); the DeviceIO action family with honest empty I/O sets
  behind `onvif.deviceio_enabled` (no relay/audio/DI hardware —
  nothing fabricated); the ver10 video-encoder configuration family
  (list + options from the advertised profiles);
  `SetSynchronizationPoint` on both media faces firing the same
  force-IDR seam GB28181 IFrameCmd uses (v4l2 mode's M2M encoder
  punctures the GOP; subprocess sources log once); and the OSD store
  loop (empty until a client creates entries).

## [0.4.0] — 2026-09-27

Synchronized minor release with [mibee-eye-rs](https://github.com/xiqing85/mibee-eye-rs/releases/tag/v0.4.0) and [mibee-eye-notebook](https://github.com/xiqing85/mibee-eye-notebook/releases/tag/v0.4.0) (same version, same day).

### Added

- **Low-resolution bandwidth-saving substream** (SPEC appendix A #20): a
  second H.264 session (default 640×360 / 400 kbps, fractional fps
  decimation) on RTSP `/sub`, the ONVIF sub profile and the web player's
  HD/SD toggle. Runtime failover chain: M2M hardware → ffmpeg (ultrafast)
  → clean disable; the M2M encoder is self-healing (queue reset + retry)
  after transport-class errors.
- **Device-level rotation baked into the stream** (SPEC appendix A #19):
  0°/180° via libcamera flips; 90°/270° through a raw-YUV rpicam-vid
  pipeline with in-process transpose and M2M hardware encode.
- **Direct in-process YUV inference input**: when the pipeline already
  holds I420 frames (rotation 90/270, v4l2 mode), AI detection consumes
  them directly — the encode → ffmpeg keyframe-decode round trip, its
  subprocess and its IDR-cadence coupling are gone, and the converted
  input preserves the frame aspect ratio.
- **ONVIF AI motion alarms** as Pull-Point MotionAlarm events.
- **Seamless MSE reconnect** (SPEC §4.1): the live timeline survives
  connection drops; stalled clients are released by a per-chunk write
  deadline instead of wedging a subscriber slot.
- **In-place camera restart** (`applied:"camera_restart"`): geometry-
  preserving camera config changes rebuild the pipeline without
  restarting the process — GB28181 registration, ONVIF and web sessions
  survive.

- **feat(substream): low-resolution bandwidth-saving substream**
  (`camera.substream.*`, SPEC appendix A #20, default off): a boot-static
  second encoder session (V4L2 M2M second open, ffmpeg fallback) fed by a
  bounded, drop-on-full tap of the post-transform main capture frames —
  640x360@15 / 400 kbps defaults. Exposed as the RTSP `/sub` mount
  (per-mount gortsplib ServerStream + fail-open routing: every non-`/sub`
  URL keeps the main stream), the ONVIF `sub` profile (GetStreamUri routes
  by ProfileToken, main profile always first for the NVR) and the web
  `GET /api/cameras/{id}/stream.sub.mse` + `capabilities.substream`.
  Recording, GB28181 and AI stay on the main stream; substream config
  changes require the full process restart (excluded from
  `applied:"camera_restart"` eligibility). Only raw-pixel capture paths
  can feed the tap — `v4l2` mode and `rpicamvid` rotation 90/270;
  enabling it elsewhere warns and disables (fail-open).
- `internal/camera/downscale.go`: nearest-neighbour I420 downscaler, Go
  twin of mibee-eye-rs `camera/downscale.rs` (same no-op guarantees).

- **Device-level rotation baked into the stream** (SPEC v1 appendix A
  #19): new `camera.rotation` key (0 | 90 | 180 | 270, clockwise
  degrees) rotates the stream for every consumer — RTSP, ONVIF, GB28181,
  recordings, snapshots and AI detection all see it, with 90/270
  swapping the announced resolution (ONVIF Profile S, `/api/status`,
  MSE, AI bbox space). Mode support: `v4l2` transposes the raw YU12
  frames in-process (full quarter-turn range); `rpicamvid` initially
  shipped 0/180 only (Pi libcamera rejects transpose transforms —
  verified live on Pi 3B / IMX219 / libcamera 0.7.1) and now covers the
  full range via the raw-YUV pipeline (entry above);
  `mtxrpicam`/`rtsp` reject non-zero values at validation.
  Validation also requires quarter turns and even capture
  dimensions for 90/270. Tier-1 rpicam-still snapshots now apply the
  stream's transform flags (`--rotation/--hflip/--vflip`) so JPEGs match
  the video orientation — flips previously missed there too. Bonus: the
  v4l2 backend now actually applies the device flips (they were silently
  ignored before), including runtime changes (web imaging / GB
  FrameMirror) via transform atomics. Previously `camera.rotation` was a
  display-only CSS convention on the web UI — retired in the same
  frontend (webui PR #11).
- **rpicamvid 90°/270° rotation via the raw-YUV pipeline**: Raspberry Pi
  libcamera rejects transpose transforms (the previous release therefore
  limited rpicamvid to 0/180), but the original ask was full
  clockwise/counter-clockwise support — rotation 90/270 now switches the
  subprocess to `--codec yuv420` (raw fixed-size I420 frames, no
  libcamera transform involved) and bakes the rotation in-process:
  transpose + flips in Go, then hardware V4L2 M2M encode (ffmpeg
  fallback) — the same architecture the Rust twin runs. Encoder is
  resolved at start (fails loud, no crash loop), opened with swapped
  dimensions; runtime flips (web imaging / GB FrameMirror) apply from
  the next frame via transform atomics; ForceIDR (DeviceControl
  IFrameCmd) now works on this path too via the M2M encoder. 0/180 keep
  the zero-CPU rpicam-vid H.264 path.
- **V4L2 M2M hardware encoder actually works now** (found live while
  bringing up the rotation pipeline; the hardware path had never run on
  real silicon — everything fell back to ffmpeg silently): three real
  bugs fixed. (a) `BufTypeVideoCaptureMplane` was **13** (SDR_CAPTURE)
  instead of **9** — every CAPTURE-side ioctl was rejected with EINVAL;
  buffer-type enum values are now pinned by test. (b) MPLANE buffer
  ioctls need `length` = plane count (QUERYBUF/QBUF/DQBUF) and the
  consumed OUTPUT buffers must be DQBUF-reclaimed each frame or the pool
  drains after nbuffers frames; the encoder now polls (POLLIN) before
  dequeuing on the O_NONBLOCK fd. (c) Codec controls must go through
  `VIDIOC_S_EXT_CTRLS` — legacy S_CTRL answers ENOTTY on bcm2835 for
  class controls. Additionally bcm2835 accepts GOP/I_PERIOD controls but
  ignores them, so keyframe cadence is enforced in software by pressing
  the (working) FORCE_KEY_FRAME button every iPeriod frames; bitrate and
  SPS/PPS repeat are set best-effort. Verified live on .118: hardware
  encode at 720x1280, periodic IDR, RTSP/snapshot/GB healthy, CPU load
  ~5.1 → ~2.9 vs the ffmpeg fallback.
- **PUT /api/config validates before persisting** (found live during the
  rotation verification): the deep-merge path wrote the YAML and
  answered 200 without validating — an invalid value (e.g.
  `camera.rotation: 45`, or a zero fps) survived to the next boot, where
  config validation exits the process → systemd restart loop, device
  down. The merged document is now parsed + validated before the atomic
  write; invalid input answers 400 and leaves the file (and the running
  service) untouched.
- **Device serial fallback** (issue #39): an empty `device.serial_number`
  no longer reaches `GetDeviceInformation` — after config/env, the boot
  probes a device-level, interface-independent identity (Raspberry Pi
  `/proc/cpuinfo` `Serial`, else the Linux machine-id, both documented
  locations) and logs the effective value. MACs are deliberately NOT
  used (dual-homed boards would flip identity); probe failure keeps the
  configured value with a warning. Unblocks the NVR's stable_id dedup
  and cross-subnet rediscovery.
- **ONVIF Pull-Point events service** (onvif-go v2.2): AI motion alarms
  now also publish as `tns1:VideoSource/MotionAlarm` while an NVR holds
  a pull-point subscription — the same accepted rising edge (edge +
  AlarmReport gate + cooldown) that feeds the GB alarm NOTIFY and the
  SPEC v1 §6 `alarm` SSE event. New config key `onvif.events_enabled`
  (default `true`); the per-subscription subtree is served on
  `/onvif/events_service/sub/` with the same SOAP auth posture, the
  service actions ride the shared path-insensitive handler. The `alarm`
  SSE event is now advertised with AI active instead of requiring
  GB28181 — the alarm bridge exists whenever AI runs.

### Fixed

- The M2M hardware encoder actually works: three UABI bugs (OUTPUT
  stride, ext-control value offset, EINTR poll) plus a self-healing
  encode loop for the bcm2835 dual-instance wedge.
- `PUT /api/config` validates over defaults — partial sections on disk
  (e.g. a substream without explicit bitrate) no longer reject their own
  config document, which also broke the live-view rotate button.
- Snapshot tier-2 transcode no longer hangs on a dead ffmpeg.
- AI model uploads over slow links (extended read deadline).
- Deploy unit drops the explicit start limit — an unreachable device
  recovers automatically.
- Shared frontend: explicit username login field, alarm toasts, mobile
  toolbar wrap (390 px), AI model panel envelope fix (the model select
  rendered empty and the upload button stayed hidden).

### Performance

- Fractional substream decimation decided before any copy; tiled YUV
  transpose; pooled sub-frame buffers (the per-kept-frame 1.4 MB tap
  copy is gone); the ffmpeg decode subprocess eliminated on YUV paths.

## [0.3.0] — 2026-09-16

Synchronized minor — complete GB/T 28181-2022 device-role coverage
(subscribe/notify framework, alarm and position reporting, PTZ command
decoding, DeviceConfig/HomePosition, X-GB-Ver negotiation, SIP-Date
seam, talkback receive). Full notes:
[GitHub release v0.3.0](https://github.com/xiqing85/mibee-eye-go/releases/tag/v0.3.0).

## [0.2.0] — 2026-09-13

### Added

- **`camera.mode: v4l2`** — generic V4L2 capture for any Linux board
  (USB/UVC included): a pure-Go V4L2 layer (`internal/v4l2`, 64-bit UABI
  struct layouts pinned by size tests, explicit stubs on 32-bit) captures
  YU12 frames in-process and encodes them via the probed V4L2 M2M encoder
  (`camera.encoder_device`, default `/dev/video11`); when no capable M2M
  node exists it falls back to a resident ffmpeg subprocess.
- Release artifacts for linux amd64 / arm64 / armv7 (goreleaser, CGO off).

### Changed

- Repository renamed **mibee-eye-raspi-go → mibee-eye-go** (multi-board
  scope); binary and service names stay `mibee-eye` for drop-in upgrades.
  Old URLs redirect.
- Relicensed **CC BY-NC 4.0 → Apache-2.0** (NOTICE carries the
  MediaMTX-MIT third-party note).
- README hardware claims tightened: local capture modes
  (`mtxrpicam`/`rpicamvid`) are Pi-specific; other boards use `v4l2`
  (capture + optional ffmpeg fallback encoder) or `rtsp` (protocol
  gateway, any Linux host).

## [0.1.0] — 2026-09-13

Initial public release (shipped under CC BY-NC 4.0; see 0.2.0 for the
Apache-2.0 relicense).

### Capabilities

- ONVIF Profile S device: Device/Media/Imaging SOAP services + WS-Discovery
  (port 8080), powered by onvif-go/v2 — byte-stable element names for NVR
  raw-SOAP matching
- GB28181 device: SIP registration (UDP/TCP), digest auth, Catalog /
  DeviceInfo / RecordInfo queries, live / playback / download RTP-PS
  streaming, SIP INFO playback control (pause/resume/seek/speed), platform
  snapshot commands — powered by gb28181-go/device
- GB 35114 A-level (optional, `-tags gb35114`): SM2 certificate REGISTER
  auth + keyed-SM3 integrity
- RTSP server (port 8554, RTP over TCP interleaved or UDP) and RTMP push
- HLS live streaming for browsers: pure-Go MPEG-TS segmenter (no ffmpeg)
- Continuous local recording: H.264 segments + `index.jsonl`, retention and
  storage caps; GB28181 playback source
- Embedded SPEC v1 web admin UI (port 8088): cookie-session + CSRF auth,
  MSE/HLS live preview, partial-merge config API, SSE events, i18n (EN/中文)
- AI detection (optional, `-tags ai`): NanoDet-Plus ONNX on keyframes via
  passive AUHub subscription, fail-open capability gating
- Camera imaging controls (brightness/contrast/saturation/sharpness/WB/
  exposure) and flips baked in via a unified restart flow
- Snapshot via HTTP GET, runtime metrics API
