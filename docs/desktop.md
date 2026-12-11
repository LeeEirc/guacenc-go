# Guacenc Studio 桌面构建与开发

## 在本机运行

| 平台 | `dist/` 中的文件 | 启动方式 |
| --- | --- | --- |
| Debian / Ubuntu | `guacenc-desktop-linux-<arch>.deb` | 使用 `sudo apt install ./dist/guacenc-desktop-linux-amd64.deb` 安装，随后从应用菜单打开 Guacenc Studio。ARM64 机器使用 arm64 包。 |
| 其他 Linux | `guacenc-desktop-linux-<arch>.tar.gz` | 安装 GTK 4.14 或以上版本、Pango 和 Cairo，解压并运行 `guacenc-desktop`。 |
| Windows | `guacenc-desktop-windows-<arch>.zip` | 解压整个目录，双击 `guacenc-desktop.exe`。 |
| macOS | `guacenc-desktop-darwin-<arch>.tar.gz` | 解压并打开 `Guacenc Studio.app`。本地交叉构建的应用尚未经过 Apple 签名和公证。 |

从窗口打开或拖入 Guacamole 录像，包括 gzip 压缩的录像。空格控制播放与暂停，拖动进度条定位，F11 切换全屏。选择 **导出 MP4**，设置文件名、帧率和编码预设后开始转码。输出为无音轨的 H.264 MP4。导出在后台运行，取消会清理临时文件。

播放器沿途保存图层、离屏缓冲区和光标状态。再次拖到已经读过的片段，会从目标之前最近的检查点恢复。首次跳入尚未读过的片段仍需处理沿途的绘图指令和图片。关闭录像会释放检查点。

播放时，如果一段图像数据缺失、无法解码，或目标图层超出引擎支持的范围，播放器会跳过该图像，继续显示后续绘图。如果 `blob` 的长度误把后续指令算进图像数据，播放器会核对指令边界，恢复可辨认的绘图和时间戳。录像末尾被截断时，可以播放到最后一次完整的画面更新。导出 MP4 时会报告解码或指令格式错误。如果文件结束时图像流仍缺少 `end`，导出会报告流编号并清理临时文件。

## 使用命令行

桌面包里的 `guacenc` 可以从终端直接运行。Linux 和 Windows 便携包将它放在桌面程序旁边，Windows 可执行文件名为 `guacenc.exe`。macOS 的路径是 `Guacenc Studio.app/Contents/MacOS/guacenc`。安装 Debian 桌面包后，用 `guacenc-go` 调用。

服务器和命令行用户可直接解压独立包 `guacenc-<target>.tar.gz`。默认包内的 `bin/` 包含 CLI 和专用编码器 `guacenc-ffmpeg`。在解压目录执行下列命令即可检查录像、在浏览器中播放和导出 MP4。Windows PowerShell 使用 `.\bin\guacenc.exe`。

```sh
./bin/guacenc info -i session.replay
./bin/guacenc play -i session.replay
./bin/guacenc video -i session.replay -o session.mp4 --fps 30
```

## 构建分层

| 路径 | 职责 |
| --- | --- |
| `desktop/` | 独立 Go 模块，包含 NSGo 窗口、原生文件选择器、播放控件和进程生命周期管理。 |
| `internal/desktopipc/` | 窗口与引擎通过匿名管道交换控制指令、播放状态和发生变化的扫描行。 |
| `internal/player/`、`internal/export/` | 播放时钟、跳转、帧采样和转码。独立的导出进程可与播放并行使用原生渲染器。 |
| `internal/renderer/`、`libguacenc/` | Go/cgo 边界和 Zig 编译的 Guacamole、Cairo、Pixman 与图像解码库。 |
| `cmd/guacenc/`、`cmake/` | 命令行和桌面工作进程入口、跨平台工具链、依赖校验与打包。 |

桌面界面使用 NSGo，在 Linux 上使用 GTK 4，在 Windows 上使用 Direct2D/DirectWrite，在 macOS 上使用 AppKit。引擎每次打开压缩录像只解压一次，跳转时从头重建绘图状态。它复用显示缓冲区，通过管道传输首尾变化行之间的预乘 RGBA 像素。窗口在屏幕刷新时显示最新帧，暂停后等待下一次更新。

## 修改界面

在 Linux 构建机上按[构建指南](build.md)安装 Go、Zig、CMake、Ninja、Meson 等工具。Linux x86-64 上可在仓库根目录运行 `make dev` 启动开发版。以下命令演示如何只构建一次引擎，再单独编辑和运行桌面模块。

```sh
make build TARGET=linux-amd64
export GUACENC_ENGINE="$PWD/dist/guacenc-linux-amd64"
cd desktop
go run .
go test ./...
```

macOS 和 Windows 也可以直接开发界面。安装 `go.mod` 指定版本的 Go，将 `GUACENC_ENGINE` 设置为本机包内引擎的绝对路径。在 macOS 上使用 `Guacenc Studio.app/Contents/MacOS/guacenc`，在 Windows PowerShell 中使用 `$env:GUACENC_ENGINE` 指向解压后的 `guacenc.exe`。进入 `desktop` 后运行 `go run .`。导出会优先使用引擎旁边的 FFmpeg，其次查找 PATH。修改 IPC、编解码逻辑或 C 库后，需要同步更新对应的引擎。

## 打包

在 Linux 上执行构建。桌面包默认包含窗口程序、匹配平台的引擎和启用了 libx264 的 FFmpeg。打包另需 GNU Make 和 NASM，交叉构建 macOS 需安装 LLVM（`llvm-nm`，Intel 还需要 `llvm-install-name-tool`），生成 Debian 安装包还需 `dpkg-deb`。

```sh
make desktop TARGET=linux-amd64
make package TARGET=linux-amd64
```

`make desktop` 生成桌面包，`make package` 生成独立 CLI 包。`TARGET` 支持 `linux-amd64`、`linux-arm64`、`windows-amd64`、`windows-arm64`、`darwin-amd64` 和 `darwin-arm64`。每个目标拥有独立的 `build/cmake/<target>/`，共享经 SHA256 验证的下载缓存。安装包和校验文件位于 `dist/`。默认包附带编码器源码和构建配方。

需要使用系统 FFmpeg 时，配置 `-DGUACENC_BUNDLE_FFMPEG=OFF`。要随包分发已有的目标平台 FFmpeg，可指定其可执行文件和相应的许可材料。

```sh
cmake --preset windows-amd64 \
  -DGUACENC_DESKTOP_FFMPEG=/opt/ffmpeg-win64/bin/ffmpeg.exe \
  -DGUACENC_DESKTOP_FFMPEG_NOTICES=/opt/ffmpeg-win64/licenses
cmake --build --preset windows-amd64 --target desktop
```

## 验证

从仓库根目录执行 `make test`，可在匹配架构的 Linux 主机运行两个模块的测试。桌面集成测试通过实际引擎验证播放、定位、导出和取消。安装 ffprobe 后还会检查编码、帧数和尺寸。界面开发时也可以针对现有引擎单独运行集成测试。

```sh
cd desktop
GUACENC_TEST_ENGINE="$GUACENC_ENGINE" go test -run TestEnginePlaybackAndExport -v
```

从根目录运行以下命令，使用发布版的原生库测量 1080p 显示像素转换和转码帧准备的耗时及分配次数。

```sh
cmake --build --preset linux-amd64 --target test-binaries
build/cmake/linux-amd64/tests/renderer.test -test.run='^$' -test.bench=DisplayImage -test.benchmem
build/cmake/linux-amd64/tests/export.test -test.run='^$' -test.bench=PrepareVideo -test.benchmem
```
