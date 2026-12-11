# Standalone CLI

Extract `guacenc-<target>.tar.gz` into its own directory and run `bin/guacenc` (`bin\guacenc.exe` on Windows). The default archive includes the H.264 encoder beside the CLI. These tools run independently of the desktop application. To call `guacenc` from any directory, add the extracted `bin/` directory to your PATH.

The desktop package also includes the CLI. On Linux and Windows the portable package places it beside `guacenc-desktop`. On macOS it is inside `Guacenc Studio.app/Contents/MacOS/`. The Debian desktop package exposes the command as `guacenc-go`.

## Commands

```sh
guacenc frames -i session.replay -o frames --format png
guacenc frames -i session.part.gz -o raw --format rgba
guacenc snapshot -i session.replay --at 1m30s -o screenshot.png
guacenc video -i session.replay -o recording.mp4 --fps 30 --size 1920x1080
guacenc play -i session.replay
guacenc play -i session.replay --no-open --listen 127.0.0.1:8080
guacenc info -i session.replay
guacenc version
```

Input filenames may have any extension. Gzip is detected by its magic bytes and expanded to a temporary file that is removed afterward. `--force` skips this tool's recording lock check. It cannot override Windows sharing restrictions or mandatory locks held by another process. This tool reads completed files; it does not tail a live recording.

The native renderer handles image export and direct playback. Video export uses the bundled FFmpeg with `libx264`, or finds `ffmpeg` on PATH when running a bare CLI. Pass `--ffmpeg /path/to/ffmpeg` to select an encoder explicitly. `--overwrite` explicitly allows replacing an existing video after successful encoding. Image directories must be empty and snapshots never overwrite existing files.

Frames retain their original dimensions, including size changes, and millisecond timestamps. `frames.jsonl` associates each file with its dimensions and timestamp. RGBA is tightly packed with straight alpha. Unchanged presentations are omitted by default, except for a final frame preserving the ending timestamp; use `--all-syncs` to include every presentation. `info` scans protocol framing without rendering: its presentation count can include events before a drawable screen exists.

Video export uses one FFmpeg process. Sampled images travel through a streaming Matroska pipe with explicit durations. Long holds are split into spans of up to 120 output frames to bound encoder buffering and keep cancellation responsive. FFmpeg converts that image to YUV and holds it across the requested number of output frames. It holds each image until the next timestamp and samples at the selected constant frame rate. The default canvas is the first frame's size, padded to even dimensions. Subsequent size changes are fitted with preserved aspect ratio and black borders. Duration is rounded up by less than one output frame; a zero-duration recording produces one frame. Audio is not exported: supported instructions follow the upstream guacenc renderer subset.

## Direct playback

`play` starts a loopback-only HTTP server and opens the bundled browser player. The native renderer reads the recording directly; no MP4 is generated. The player supports pause/resume, 0.1–16× speed, seeking, resizing and fullscreen. The printed URL contains a random token. All assets are embedded, so no network access or JavaScript package installation is needed.

An independent parser scan discovers duration. Playback saves drawing checkpoints as it reads the recording. Seeking resumes from the closest saved point at or before the requested time and skips intermediate frame composition. A first seek into unseen footage still processes the intervening drawing and image instructions. Checkpoints use a 128 MiB storage budget per player and become more widely spaced as the recording grows. Pause during seeking keeps the selected image visible. `Ctrl+C` stops the server and cancels rendering. Browser access requires the command to keep running.
