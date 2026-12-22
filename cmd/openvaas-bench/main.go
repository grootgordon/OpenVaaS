// Command openvaas-bench measures what one worker produces: it runs a
// fixed set of sources through a fixed set of renditions and encoder
// presets on an in-process OpenMPS, and reports the output minutes per
// worker hour and the CPU seconds per output minute (D4,
// DESIGN-PLATFORM.md 9.3).
//
//	go run ./cmd/openvaas-bench -out docs/ops/BENCHMARK.md
//	go run ./cmd/openvaas-bench -duration 30 -encoders libx264,h264_videotoolbox
//
// Software and hardware encoders are reported separately: a hardware
// encoder is named explicitly (Video.Codec is passed to ffmpeg as is).
// Jobs run one after another, so every row is the cost of one job on one
// worker slot.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

const (
	tenantID = 1001
	bucket   = "mps-1001"
)

type source struct{ name, size, fps string }

type rendition struct {
	name          string
	width, height int
	bitrate       string // kbps
}

type row struct {
	encoder, source, rendition, preset string
	minutes, wall, cpu                 float64
}

func main() {
	out := flag.String("out", "", "write the report to this Markdown file (default: stdout only)")
	duration := flag.Int("duration", 60, "length of every source in seconds")
	sourcesFlag := flag.String("sources", "720p:1280x720:30,1080p:1920x1080:30", "sources as name:WxH:fps")
	renditionsFlag := flag.String("renditions", "360p:640x360:800,720p:1280x720:2500,1080p:1920x1080:5000", "renditions as name:WxH:kbps")
	presets := flag.String("presets", "veryfast,medium", "encoder presets")
	encoders := flag.String("encoders", "libx264", "encoders: libx264, libx265, or a specific one such as h264_videotoolbox")
	files := flag.String("files", "", "use these local video files as sources instead of the synthetic ones (comma separated)")
	flag.Parse()

	var sources []source
	for _, s := range strings.Split(*sourcesFlag, ",") {
		f := strings.Split(s, ":")
		if len(f) != 3 {
			fail(fmt.Errorf("bad source %q", s))
		}
		sources = append(sources, source{name: f[0], size: f[1], fps: f[2]})
	}
	var renditions []rendition
	for _, r := range strings.Split(*renditionsFlag, ",") {
		f := strings.Split(r, ":")
		if len(f) != 3 {
			fail(fmt.Errorf("bad rendition %q", r))
		}
		w, h := splitSize(f[1])
		renditions = append(renditions, rendition{f[0], w, h, f[2]})
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	dir, err := os.MkdirTemp("", "openvaas-bench.")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)
	cfg := mps.DefaultConfig(filepath.Join(dir, "mps"))
	cfg.Storage.Stores["local"] = storage.StoreConfig{Type: "fs", Root: filepath.Join(dir, "objects")}
	cfg.Worker.Concurrency = 1
	cfg.Worker.PollInterval = 100 * time.Millisecond
	srv, err := mps.New(cfg, logger)
	if err != nil {
		fail(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartBackground(ctx)

	objects := srv.Stores().Default()

	// Sources: real files when given, otherwise a moving pattern with an
	// audio track, one per size.
	sourceKeys := map[string]string{}
	sourceMinutes := map[string]float64{}
	for _, s := range sources {
		sourceMinutes[s.name] = float64(*duration) / 60
	}
	if *files != "" {
		sources = nil
		for _, path := range strings.Split(*files, ",") {
			name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			sources = append(sources, source{name: name})
			sourceKeys[name] = "bench/" + name + filepath.Ext(path)
			sourceMinutes[name] = 0 // filled in below
			if err := putFile(ctx, objects, bucket, sourceKeys[name], path); err != nil {
				fail(err)
			}
			if pr, err := ffmpeg.NewRunner("ffmpeg", "ffprobe", dir).Probe(ctx, path); err == nil {
				sourceMinutes[name] = pr.Duration() / 60
			}
			fmt.Fprintf(os.Stderr, "source %s ready (%.1f minutes)\n", name, sourceMinutes[name])
		}
	}
	for _, s := range sources {
		if _, ok := sourceKeys[s.name]; ok && *files != "" {
			continue
		}
		local := filepath.Join(dir, s.name+".mp4")
		args := []string{"-y", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%s:rate=%s:duration=%d", s.size, s.fps, *duration),
			"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:duration=%d", *duration),
			"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", local}
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			fail(fmt.Errorf("generate %s: %v: %s", s.name, err, out))
		}
		key := "bench/" + s.name + ".mp4"
		if err := putFile(ctx, objects, bucket, key, local); err != nil {
			fail(err)
		}
		sourceKeys[s.name] = key
		fmt.Fprintf(os.Stderr, "source %s ready\n", s.name)
	}

	var rows []row
	for _, enc := range strings.Split(*encoders, ",") {
		for _, preset := range strings.Split(*presets, ",") {
			for _, src := range sources {
				for _, r := range renditions {
					row, err := runOne(ctx, srv, src, sourceKeys[src.name], r, enc, preset, sourceMinutes[src.name])
					if err != nil {
						fmt.Fprintf(os.Stderr, "skip %s/%s/%s/%s: %v\n", enc, preset, src.name, r.name, err)
						continue
					}
					rows = append(rows, row)
					fmt.Fprintf(os.Stderr, "%-20s %-6s %-6s %-8s %5.1fs wall %6.1fs cpu\n", enc, src.name, r.name, preset, row.wall, row.cpu)
				}
			}
		}
	}
	report := render(rows, *duration, *sourcesFlag, *renditionsFlag, *presets, *encoders, *files == "")
	if *out == "" {
		fmt.Print(report)
		return
	}
	if err := os.WriteFile(*out, []byte(report), 0o644); err != nil {
		fail(err)
	}
	fmt.Fprintln(os.Stderr, "wrote", *out)
}

func runOne(ctx context.Context, srv *mps.Server, src source, key string, r rendition, encoder, preset string, minutes float64) (row, error) {
	codec := encoder
	switch encoder {
	case "libx264":
		codec = "H.264"
	case "libx265":
		codec = "H.265"
	}
	tpl := ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: codec, Width: r.width, Height: r.height, Bitrate: r.bitrate, Preset: preset},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "128"},
	}
	raw, _ := json.Marshal(tpl)
	name := fmt.Sprintf("bench-%s-%s-%s", encoder, preset, r.name)
	t, err := srv.Service().CreateTemplate(ctx, mps.KindTranscode, tenantID, name, string(raw), mps.ValidateTranscodeConfig)
	if err != nil {
		return row{}, err
	}
	out := fmt.Sprintf("bench/out/%s-%s-%s-%s.mp4", encoder, preset, src.name, r.name)

	cpu0, wall0 := usage(), time.Now()
	jobs, err := srv.Service().SubmitJobs(ctx, tenantID, mps.SubmitJobsInput{
		Input:   mps.Input{Bucket: bucket, Object: key},
		Outputs: []mps.Output{{OutputObject: out, TemplateID: openapi.FlexInt64(t.ID)}},
	})
	if err != nil {
		return row{}, err
	}
	job, err := srv.Store().GetJob(ctx, jobs[0].ID)
	for err == nil && !mps.Terminal(job.State) {
		time.Sleep(50 * time.Millisecond)
		job, err = srv.Store().GetJob(ctx, jobs[0].ID)
	}
	if err != nil {
		return row{}, err
	}
	if job.State != mps.StateSuccess {
		return row{}, fmt.Errorf("job %s: %s %s", job.State, job.Code, job.Message)
	}
	wall := time.Since(wall0).Seconds()
	cpu := usage() - cpu0
	return row{encoder: encoder, source: src.name, rendition: r.name, preset: preset, minutes: minutes, wall: wall, cpu: cpu}, nil
}

// usage returns the CPU seconds this process and its children (ffmpeg)
// have used so far.
func usage() float64 {
	var self, children syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &self)
	_ = syscall.Getrusage(syscall.RUSAGE_CHILDREN, &children)
	return tv(self.Utime) + tv(self.Stime) + tv(children.Utime) + tv(children.Stime)
}

func tv(t syscall.Timeval) float64 { return float64(t.Sec) + float64(t.Usec)/1e6 }

func putFile(ctx context.Context, st storage.Store, bucket, key, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	_, err = st.Put(ctx, bucket, key, f, info.Size(), storage.PutOptions{})
	return err
}

func splitSize(s string) (int, int) {
	w, h, _ := strings.Cut(s, "x")
	wi, _ := strconv.Atoi(w)
	hi, _ := strconv.Atoi(h)
	return wi, hi
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "bench:", err)
	os.Exit(1)
}

// ---------------------------------------------------------------- report

func render(rows []row, duration int, sources, renditions, presets, encoders string, synthetic bool) string {
	var b strings.Builder
	b.WriteString("# OpenMPS 性能基线（D4）\n\n")
	fmt.Fprintf(&b, "> 由 `go run ./cmd/openvaas-bench -duration %d -sources %s -renditions %s -presets %s -encoders %s` 生成，%s。\n",
		duration, sources, renditions, presets, encoders, time.Now().Format("2006-01-02"))
	b.WriteString("> 作业逐个串行执行，每行是一个作业在单个 worker 槽位上的成本；CPU 时间是基准进程及其子进程（ffmpeg）的用户态 + 内核态时间。\n\n")

	b.WriteString("## 环境\n\n")
	fmt.Fprintf(&b, "- CPU：%s（%d 逻辑核）\n", cpuModel(), runtime.NumCPU())
	fmt.Fprintf(&b, "- 内存：%s\n", memory())
	fmt.Fprintf(&b, "- 系统：%s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "- FFmpeg：%s\n", ffmpegVersion())
	if synthetic {
		fmt.Fprintf(&b, "- 片源：每个 %d 秒，testsrc2 + 正弦音轨，libx264 veryfast 预编码（合成片源）\n\n", duration)
	} else {
		b.WriteString("- 片源：命令行给定的真实文件\n\n")
	}

	b.WriteString("## 汇总\n\n")
	b.WriteString("| 编码器 | 类别 | 产出分钟 / worker 小时 | CPU 秒 / 产出分钟 | 作业数 |\n|---|---|---|---|---|\n")
	byEncoder := map[string][]row{}
	var order []string
	for _, r := range rows {
		if _, ok := byEncoder[r.encoder]; !ok {
			order = append(order, r.encoder)
		}
		byEncoder[r.encoder] = append(byEncoder[r.encoder], r)
	}
	for _, enc := range order {
		var minutes, wall, cpu float64
		for _, r := range byEncoder[enc] {
			minutes += r.minutes
			wall += r.wall
			cpu += r.cpu
		}
		kind := "软件"
		if !strings.HasPrefix(enc, "lib") {
			kind = "硬件 / 专用编码器"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %.1f | %.1f | %d |\n", enc, kind, minutes/(wall/3600), cpu/minutes, len(byEncoder[enc]))
	}
	b.WriteString("\n## 明细\n\n")
	b.WriteString("| 编码器 | 片源 | 清晰度 | 预设 | 产出分钟 | 墙钟秒 | CPU 秒 | 倍速 |\n|---|---|---|---|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %.1f | %.1f | %.1f | %.1fx |\n",
			r.encoder, r.source, r.rendition, r.preset, r.minutes, r.wall, r.cpu, r.minutes*60/r.wall)
	}
	b.WriteString("\n注意：\n\n")
	b.WriteString("- 合成片源（测试图案）远比真实拍摄素材好压，上表的数字是**上限**；容量规划要用业务方的真实片源重跑（`-files a.mp4,b.mp4`）。\n")
	b.WriteString("- 硬件编码器不接受 x264 的预设，`-presets` 对它没有影响，两组预设下的数字相同属正常。\n")
	b.WriteString("- 硬件编码的 CPU 时间只含 CPU 侧（解码、滤镜、封装），不含 GPU。\n")
	b.WriteString("\n读法：\n\n")
	b.WriteString("- **产出分钟 / worker 小时**：一个 worker 连续转码一小时能产出的成片分钟数；用目标每小时要转的分钟数除以它，就是需要的 worker 数。\n")
	b.WriteString("- **CPU 秒 / 产出分钟**：每产出一分钟成片消耗的 CPU 时间；硬件编码的数字只含 CPU 侧（解码、滤镜、封装），不含 GPU。\n")
	return b.String()
}

func cpuModel() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if name, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) == "model name" {
				return strings.TrimSpace(value)
			}
		}
	}
	return "unknown"
}

func memory() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
				return fmt.Sprintf("%.0f GB", float64(n)/(1<<30))
			}
		}
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				return strings.TrimSpace(strings.TrimPrefix(line, "MemTotal:"))
			}
		}
	}
	return "unknown"
}

func ffmpegVersion() string {
	out, err := exec.Command("ffmpeg", "-version").Output()
	if err != nil {
		return "unknown"
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}
