# Guacenc desktop encoder

The bundled FFmpeg 7.1.5 executable includes libx264 from commit
31e19f92f00c7003fa115047ce50978bc98c3a0d. Their original source archives
and license texts accompany this recipe. The Darwin build removes one
redundant linker flag from FFmpeg in `cmake/PatchFFmpegDarwin.cmake`. The Go application starts the
encoder as a separate program. See FFmpeg's LICENSE.md and COPYING.GPLv2,
and x264's COPYING.x264.

In the extracted release package, open the encoder’s `ffmpeg/source/` directory
under the license notices. It contains this guide, the source archives and
`CMakeLists.txt`. On Linux with Zig 0.17.1, CMake 3.24+, GNU Make,
pkg-config and NASM 2.13+ installed, run

```sh
cmake -S . -B build-encoder -DGUACENC_TARGET=linux-amd64
cmake --build build-encoder --target encoder-ffmpeg
```

The executable is under `build-encoder/encoder/install/bin/`. Targets are
`linux-amd64`, `linux-arm64`, `windows-amd64`, `windows-arm64`,
`darwin-amd64` and `darwin-arm64`. Darwin targets also require LLVM’s `llvm-nm` and the macOS SDK
specified by `cmake/macos-sdk.lock.json` or `-DGUACENC_MACOS_SDK=...`.
