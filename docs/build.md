# Build and package guacenc

Build on Linux with Go 1.27.4, Zig 0.17.1, CMake 3.24+, Ninja, Meson, pkg-config, and xz. Install GNU Make and NASM for the bundled encoder. NASM also enables x86 JPEG SIMD. macOS packages use LLVM (`llvm-nm` and, on Intel, `llvm-install-name-tool`). Toolchain versions are pinned in `mise.toml` and `libguacenc/deps.lock.json`. Put the pinned Go/Zig tools on PATH; `GOROOT` must refer to that Go installation if it is set.

CMake downloads the checksum-pinned C dependencies, builds them with Zig, and invokes Go/cgo to link the executable. All native dependencies are built from source in the target's own build directory. Cairo and Pixman use Meson.

| CMake preset | Zig target | Executable |
| --- | --- | --- |
| `linux-amd64` | `x86_64-linux-musl` | Static Linux x86-64 |
| `linux-arm64` | `aarch64-linux-musl` | Static Linux ARM64 |
| `windows-amd64` | `x86_64-windows-gnu` | Windows 10+ x86-64 |
| `windows-arm64` | `aarch64-windows-gnu` | Windows 10+ ARM64 |
| `darwin-amd64` | `x86_64-macos.13.0` | macOS 13+ Intel |
| `darwin-arm64` | `aarch64-macos.13.0` | macOS 13+ Apple Silicon |

```sh
cmake --preset linux-amd64
cmake --build --preset linux-amd64
ctest --preset linux-amd64

# Cross-compile from the same Linux host by choosing another preset.
cmake --preset windows-arm64
cmake --build --preset windows-arm64
cmake --preset darwin-arm64
cmake --build --preset darwin-arm64

# Package the application with CPack, or install it locally.
cmake --build --preset linux-amd64 --target release
cmake --install build/cmake/linux-amd64 --prefix /opt/guacenc
```

Executables are written to `dist/guacenc-<target>` (`.exe` for Windows). The `release` target, also available as `make package TARGET=<target>`, writes `dist/guacenc-<target>.tar.gz` and its SHA256 checksum. The default archive contains `bin/guacenc`, its private `bin/guacenc-ffmpeg` encoder, and dependency notices under `share/licenses/guacenc/`. The encoder's licenses, corresponding sources, and rebuild recipe are under `share/licenses/guacenc/ffmpeg/`. Configure with `-DGUACENC_BUNDLE_FFMPEG=OFF` for a package that uses a system FFmpeg. The standard build and `cmake --install` provide the bare CLI. The separate `desktop` target creates native application bundles. The six presets have separate directories under `build/cmake/`, where Ninja reuses unchanged dependency builds. Use a fresh build directory when changing the toolchain.

`--target native` builds only the C libraries. `--target check` builds and runs tests on a matching host. `--target test-binaries` cross-compiles tests to `build/cmake/<target>/tests/`; run those binaries on the target OS, with their corresponding package directories as the working directory. `-DGUACENC_BUILD_EXAMPLE=ON` also builds the standalone C ABI example.

Guacamole, Cairo, Pixman, and image codecs are statically linked. Linux uses musl for full static linking; Windows and macOS use their operating system libraries. Cairo's desktop/font backends are disabled.

For macOS, CMake downloads the macOS 13.3 system SDK from [joseluisq/macosx-sdks](https://github.com/joseluisq/macosx-sdks/releases/tag/13.3), verifies the SHA256 in `cmake/macos-sdk.lock.json`, and caches it under `build/sdks/`. This SDK supplies system headers and linker descriptions such as Go's `libresolv` dependency. A local SDK can be selected with `-DGUACENC_MACOS_SDK=/opt/sdk/MacOSX.sdk`; `-DGUACENC_DOWNLOAD_MACOS_SDK=OFF` disables downloading. macOS builds omit DWARF information to avoid requiring Apple's host `dsymutil` on Linux.

## GitHub Actions and releases

Open **Actions → build → Run workflow** and select the branch to build. Leave **release_tag** empty to build, test, and download the workflow artifacts. To publish a release, enter a version tag such as `v0.0.1`. After all six targets pass, the workflow creates the tag on the tested commit and publishes the CLI archives, desktop packages, and their SHA256 files to GitHub Releases. An existing tag must point to the tested commit.

You can also start a release by pushing a version tag from the commit you want to ship.

```sh
git tag v0.0.1
git push origin v0.0.1
```

Each Ubuntu build job compiles the dependencies, application, and test binaries from source. Workflow artifacts preserve the `dist/` and `build/cmake/<target>/tests/` paths. Runtime jobs download them under `incoming/` and execute the test binaries on matching Linux, Windows, and macOS runners.

Native runtime validation includes Windows ARM64 on `windows-11-arm`, Intel macOS on `macos-26-intel`, and Apple Silicon macOS on `macos-26`. Each job checks the runner and application OS/architecture, then executes the renderer, export, playback, and CLI test binaries built on Linux. Test logs are uploaded as `runtime-logs-<target>`, including when a test fails. Apple Silicon installs FFmpeg with Homebrew. Intel macOS uses checksum-pinned FFmpeg and ffprobe binaries for video tests. Windows video integration tests skip when FFmpeg is unavailable.
