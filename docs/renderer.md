# Rendering and tests

The CLI and desktop application share a rendering engine. Zig compiles the Guacamole 1.6.0 parser, instruction handlers, PNG and WebP decoders, and Cairo compositor. The JPEG adapter returns libjpeg-turbo decoding errors to the renderer so playback can discard a damaged image. Go calls the native renderer through cgo.

The public C ABI is `libguacenc/include/guacenc/renderer.h`. Frames from `renderer.Render` own their pixel bytes. The player uses `RenderBorrowed` to access native pixels for the duration of a callback and copies only the frames it retains. Their internal format is native-endian premultiplied ARGB32 (BGRA bytes on little-endian systems); `RGBA()` returns independent straight-alpha RGBA pixels. Native frames are borrowed only for the callback duration. Rendering sessions are serialized because upstream's layer compositor has shared sort state. Use separate processes for parallel recording renders.

Tests cover pixel/alpha accuracy, layers and cursors, PNG/JPEG/WebP, original and changing resolutions, timestamps, gzip errors, malformed instructions, callbacks and cancellation, concurrent sessions, file locks, image metadata, FFmpeg timing and decoded colors, and playback controls. FFmpeg integration tests run when FFmpeg/ffprobe are available.

The vendored Guacamole source remains unmodified. The standard-library Go tool `go run ./tools/vendor` refreshes it from the pinned upstream archive; `--archive` uses a local download and `--output` writes to an isolated destination for review. Updating the upstream version requires updating the pinned archive/checksums and reviewing parser/display interfaces. All upstream LICENSE and NOTICE files remain in `libguacenc/vendor/guacamole/`.

Private recording regression tests can consume independently generated baseline hashes without adding recordings to Git:

```sh
GUACENC_RECORDINGS_DIR="$PWD" \
GUACENC_BASELINE_DIR="$PWD/build/verification/baseline" \
ctest --preset linux-amd64
```

The baseline directory must contain `summary.jsonl` and one `<recording-name>.jsonl` per input. Each frame records timestamp, dimensions and a SHA256 of its native pixel bytes. Tests reject missing recordings and never update expectations automatically.
