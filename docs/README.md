# 项目文档

## 快速开始

打开 Guacenc Studio，拖入录像即可播放，点击 **导出 MP4** 可保存视频。使用命令行时，先解压独立 CLI 包，再从解压目录运行以下命令。

```sh
./bin/guacenc play -i session.replay
./bin/guacenc video -i session.replay -o session.mp4
```

## 项目结构

| 目录 | 用途 |
| --- | --- |
| `cmd/guacenc/` | CLI 入口，也是桌面应用调用的引擎进程 |
| `desktop/` | 桌面应用，独立 Go 模块 |
| `internal/` | Go 渲染接口、播放器、导出和进程通信 |
| `libguacenc/` | C 渲染器、公共头文件和 Guacamole 源码 |
| `cmake/` | 依赖构建、交叉编译和打包 |
| `tests/data/`、`tools/vendor/` | 解码测试样图、Guacamole 源码更新工具 |

## 详细指南

[命令行用法](cli.md) · [桌面安装与开发](desktop.md) · [构建、打包与发布](build.md) · [渲染与测试](renderer.md) · [编码器重建](encoder/README.md)
