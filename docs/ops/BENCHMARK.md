# OpenMPS 性能基线（D4）

> 由 `go run ./cmd/openvaas-bench -duration 60 -sources 720p:1280x720:30,1080p:1920x1080:30 -renditions 360p:640x360:800,720p:1280x720:2500,1080p:1920x1080:5000 -presets veryfast,medium -encoders libx264,h264_videotoolbox` 生成，2026-12-22。
> 作业逐个串行执行，每行是一个作业在单个 worker 槽位上的成本；CPU 时间是基准进程及其子进程（ffmpeg）的用户态 + 内核态时间。

## 环境

- CPU：Intel(R) Core(TM) i7-4770HQ CPU @ 2.20GHz（8 逻辑核）
- 内存：16 GB
- 系统：darwin/amd64
- FFmpeg：ffmpeg version 5.1.2 Copyright (c) 2000-2022 the FFmpeg developers
- 片源：每个 60 秒，testsrc2 + 正弦音轨，libx264 veryfast 预编码（合成片源）

## 汇总

| 编码器 | 类别 | 产出分钟 / worker 小时 | CPU 秒 / 产出分钟 | 作业数 |
|---|---|---|---|---|
| `libx264` | 软件 | 231.8 | 89.5 | 12 |
| `h264_videotoolbox` | 硬件 / 专用编码器 | 431.0 | 21.2 | 12 |

## 明细

| 编码器 | 片源 | 清晰度 | 预设 | 产出分钟 | 墙钟秒 | CPU 秒 | 倍速 |
|---|---|---|---|---|---|---|---|
| `libx264` | 720p | 360p | veryfast | 1.0 | 6.4 | 23.4 | 9.4x |
| `libx264` | 720p | 720p | veryfast | 1.0 | 9.7 | 49.2 | 6.2x |
| `libx264` | 720p | 1080p | veryfast | 1.0 | 15.1 | 85.9 | 4.0x |
| `libx264` | 1080p | 360p | veryfast | 1.0 | 8.3 | 37.1 | 7.2x |
| `libx264` | 1080p | 720p | veryfast | 1.0 | 13.3 | 69.9 | 4.5x |
| `libx264` | 1080p | 1080p | veryfast | 1.0 | 18.3 | 109.3 | 3.3x |
| `libx264` | 720p | 360p | medium | 1.0 | 10.0 | 43.1 | 6.0x |
| `libx264` | 720p | 720p | medium | 1.0 | 16.2 | 102.8 | 3.7x |
| `libx264` | 720p | 1080p | medium | 1.0 | 25.3 | 160.9 | 2.4x |
| `libx264` | 1080p | 360p | medium | 1.0 | 10.5 | 53.7 | 5.7x |
| `libx264` | 1080p | 720p | medium | 1.0 | 20.6 | 132.0 | 2.9x |
| `libx264` | 1080p | 1080p | medium | 1.0 | 32.8 | 206.8 | 1.8x |
| `h264_videotoolbox` | 720p | 360p | veryfast | 1.0 | 7.3 | 15.8 | 8.3x |
| `h264_videotoolbox` | 720p | 720p | veryfast | 1.0 | 6.4 | 12.6 | 9.3x |
| `h264_videotoolbox` | 720p | 1080p | veryfast | 1.0 | 8.6 | 15.0 | 6.9x |
| `h264_videotoolbox` | 1080p | 360p | veryfast | 1.0 | 8.3 | 27.5 | 7.2x |
| `h264_videotoolbox` | 1080p | 720p | veryfast | 1.0 | 10.2 | 33.7 | 5.9x |
| `h264_videotoolbox` | 1080p | 1080p | veryfast | 1.0 | 9.5 | 24.4 | 6.3x |
| `h264_videotoolbox` | 720p | 360p | medium | 1.0 | 7.0 | 15.7 | 8.6x |
| `h264_videotoolbox` | 720p | 720p | medium | 1.0 | 6.7 | 12.5 | 8.9x |
| `h264_videotoolbox` | 720p | 1080p | medium | 1.0 | 8.9 | 15.5 | 6.7x |
| `h264_videotoolbox` | 1080p | 360p | medium | 1.0 | 8.4 | 27.4 | 7.1x |
| `h264_videotoolbox` | 1080p | 720p | medium | 1.0 | 9.4 | 32.2 | 6.4x |
| `h264_videotoolbox` | 1080p | 1080p | medium | 1.0 | 9.4 | 22.6 | 6.4x |

注意：

- 合成片源（测试图案）远比真实拍摄素材好压，上表的数字是**上限**；容量规划要用业务方的真实片源重跑（`-files a.mp4,b.mp4`）。
- 硬件编码器不接受 x264 的预设，`-presets` 对它没有影响，两组预设下的数字相同属正常。
- 硬件编码的 CPU 时间只含 CPU 侧（解码、滤镜、封装），不含 GPU。

读法：

- **产出分钟 / worker 小时**：一个 worker 连续转码一小时能产出的成片分钟数；用目标每小时要转的分钟数除以它，就是需要的 worker 数。
- **CPU 秒 / 产出分钟**：每产出一分钟成片消耗的 CPU 时间；硬件编码的数字只含 CPU 侧（解码、滤镜、封装），不含 GPU。
