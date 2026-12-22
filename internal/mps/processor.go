package mps

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/hlsutil"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// processor carries the per-job state of one execution.
type processor struct {
	w         *Worker
	job       *Job
	dir       string
	inputPath string
	outRoot   string
	inStore   storage.Store
	inBucket  string
	outStore  storage.Store
	outBucket string
	report    func(int)

	// outputs holds the per-output state and progress of a transcode job;
	// save persists it (throttled for progress, immediate for changes of
	// state) so that finished outputs survive a later failure.
	outputs  []Output
	save     func()
	lastSave time.Time
}

// setOutput records the state and progress of one output.
func (p *processor) setOutput(index int, state string, percent int) {
	if index < 0 || index >= len(p.outputs) {
		return
	}
	changed := p.outputs[index].State != state
	p.outputs[index].State = state
	if percent > p.outputs[index].Percent {
		p.outputs[index].Percent = percent
	}
	if p.save == nil {
		return
	}
	if changed || time.Since(p.lastSave) >= time.Second {
		p.lastSave = time.Now()
		p.save()
	}
}

func (w *Worker) process(ctx context.Context, job *Job, report func(int)) (*JobResult, error) {
	// Each worker owns a directory below the work dir, so cleaning up
	// after a crash never touches another worker's jobs.
	dir := filepath.Join(w.cfg.WorkDir, safeName(w.cfg.ID), job.ID)
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "in"), 0o755); err != nil {
		return nil, err
	}
	// The directory is removed by runJob once the ffmpeg logs have been
	// collected.

	// Buckets resolve inside the job's tenant: a platform store for
	// platform buckets, a client built from the tenant's own credentials
	// for its own buckets.
	inBucket, inStore, err := w.svc.ResolveBucketStore(ctx, job.TenantID, job.Input.Bucket)
	if err != nil {
		return nil, err
	}
	downloadStart := time.Now()
	inputPath, err := w.downloadInput(ctx, inStore, inBucket.Name, job.Input.Object, filepath.Join(dir, "in"))
	if err != nil {
		return nil, err
	}
	w.observePhase(job, "download", downloadStart)
	outBucketName := job.OutputBucket
	if outBucketName == "" {
		outBucketName = job.Input.Bucket
	}
	outBucket, outStore, err := w.svc.ResolveBucketStore(ctx, job.TenantID, outBucketName)
	if err != nil {
		return nil, err
	}
	p := &processor{
		w: w, job: job, dir: dir, inputPath: inputPath, outRoot: filepath.Join(dir, "out"),
		inStore: inStore, inBucket: inBucket.Name, outStore: outStore, outBucket: outBucket.Name, report: report,
	}
	if job.Type == JobTypeTranscode {
		requested := job.RequestOutputs
		if requested == nil {
			requested = job.Outputs
		}
		p.outputs = make([]Output, len(requested))
		for i, o := range requested {
			p.outputs[i] = o
			p.outputs[i].State = StateSubmitted
		}
		p.save = func() {
			if err := w.store.SavePartialResult(ctx, job.ID, &JobResult{Outputs: p.outputs}); err != nil && ctx.Err() == nil {
				w.logger.Warn("mps: failed to save partial result", "job_id", job.ID, "error", err)
			}
		}
		p.save()
	}
	switch job.Type {
	case JobTypeTranscode:
		return p.transcode(ctx)
	case JobTypeSnapshot:
		return p.snapshot(ctx)
	case JobTypeMediaInfo:
		return p.mediaInfo(ctx)
	case JobTypeAnalysis:
		return p.analysis(ctx)
	}
	return nil, fmt.Errorf("unsupported job type %q", job.Type)
}

// ---------------------------------------------------------------- io helpers

func (w *Worker) downloadInput(ctx context.Context, st storage.Store, bucket, key, destDir string) (string, error) {
	if strings.HasSuffix(strings.ToLower(key), ".m3u8") {
		// An HLS package: fetch the playlist and every segment next to it.
		prefix := path.Dir(key)
		if prefix == "." {
			prefix = ""
		}
		objs, err := st.List(ctx, bucket, prefix, 0)
		if err != nil {
			return "", fmt.Errorf("list input package: %w", err)
		}
		for _, o := range objs {
			rel := strings.TrimPrefix(strings.TrimPrefix(o.Key, prefix), "/")
			if rel == "" || strings.Contains(rel, "..") {
				continue
			}
			if _, err := w.downloadFile(ctx, st, bucket, o.Key, filepath.Join(destDir, filepath.FromSlash(rel))); err != nil {
				return "", err
			}
		}
		local := filepath.Join(destDir, filepath.FromSlash(path.Base(key)))
		if _, err := os.Stat(local); err != nil {
			return "", fmt.Errorf("input playlist %s: %w", key, storage.ErrNotFound)
		}
		return local, nil
	}
	return w.downloadFile(ctx, st, bucket, key, filepath.Join(destDir, filepath.FromSlash(path.Base(key))))
}

func (w *Worker) downloadFile(ctx context.Context, st storage.Store, bucket, key, dest string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	err := withRetry(ctx, ioAttempts, func() error {
		rc, info, err := st.Get(ctx, bucket, key, storage.GetOptions{})
		if err != nil {
			return fmt.Errorf("download %s/%s: %w", bucket, key, err)
		}
		defer rc.Close()
		if err := checkDiskSpace(filepath.Dir(dest), info.Size); err != nil {
			return err
		}
		f, err := os.Create(dest)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, rc)
		if err != nil {
			f.Close()
			return fmt.Errorf("download %s/%s: %w", bucket, key, err)
		}
		if err := f.Close(); err != nil {
			return err
		}
		if info.Size >= 0 && n != info.Size {
			return fmt.Errorf("download %s/%s: short read (%d of %d bytes)", bucket, key, n, info.Size)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return dest, nil
}

// ioAttempts is how often a download or an upload of one object is tried.
const ioAttempts = 3

// errInsufficientStorage marks a download that would not fit on disk. It
// is not retried: the job fails with a clear code (DESIGN-PLATFORM.md 9.1).
var errInsufficientStorage = errors.New("insufficient storage space")

// diskHeadroom is kept free next to the object being downloaded.
const diskHeadroom = 64 << 20

func checkDiskSpace(dir string, size int64) error {
	if size <= 0 {
		return nil
	}
	free, err := diskFree(dir)
	if err != nil || free < 0 {
		return nil // unknown: let the write fail if it must
	}
	if need := size + diskHeadroom; free < need {
		return fmt.Errorf("%w: %d bytes needed, %d bytes free", errInsufficientStorage, need, free)
	}
	return nil
}

// withRetry runs fn until it succeeds or the attempts are used up, with a
// short backoff. Deterministic failures (a missing object, a cancelled
// context, not enough disk) are not retried.
func withRetry(ctx context.Context, attempts int, fn func() error) error {
	var err error
	for i := 0; i < attempts; i++ {
		err = fn()
		if err == nil || !isRetryable(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(300*(1<<uint(i))) * time.Millisecond):
		}
	}
	return err
}

// safeName makes an identifier usable as a directory name.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "worker"
	}
	return b.String()
}

func (p *processor) upload(ctx context.Context, key, localPath string) (storage.ObjectInfo, error) {
	var info storage.ObjectInfo
	err := withRetry(ctx, ioAttempts, func() error {
		f, err := os.Open(localPath)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		info, err = p.outStore.Put(ctx, p.outBucket, key, f, st.Size(), storage.PutOptions{ContentType: storage.ContentTypeFor(key)})
		if err != nil {
			return fmt.Errorf("upload %s/%s: %w", p.outBucket, key, err)
		}
		return nil
	})
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	return info, nil
}

func (p *processor) uploadBytes(ctx context.Context, key string, data []byte) (storage.ObjectInfo, error) {
	var info storage.ObjectInfo
	err := withRetry(ctx, ioAttempts, func() error {
		var err error
		info, err = p.outStore.Put(ctx, p.outBucket, key, bytes.NewReader(data), int64(len(data)),
			storage.PutOptions{ContentType: storage.ContentTypeFor(key)})
		if err != nil {
			return fmt.Errorf("upload %s/%s: %w", p.outBucket, key, err)
		}
		return nil
	})
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	return info, nil
}

// listFiles returns every regular file below dir, keyed by its path relative
// to dir.
func listFiles(dir string) map[string]bool {
	out := map[string]bool{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		out[filepath.ToSlash(rel)] = true
		return nil
	})
	return out
}

func relSlash(base, target string) string {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return filepath.ToSlash(target)
	}
	return filepath.ToSlash(rel)
}

func (p *processor) logFile(name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(p.dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

// ---------------------------------------------------------------- transcode

func (p *processor) transcode(ctx context.Context) (*JobResult, error) {
	probeStart := time.Now()
	src, err := p.w.runner.Probe(ctx, p.inputPath)
	if err != nil {
		return nil, fmt.Errorf("probe input: %w", err)
	}
	p.w.observePhase(p.job, "probe", probeStart)
	duration := src.Duration()

	type item struct {
		index int
		out   Output
	}
	type group struct {
		object string
		items  []item
	}
	var groups []*group
	byObject := map[string]*group{}
	for i, o := range p.outputs {
		g := byObject[o.OutputObject]
		if g == nil {
			g = &group{object: o.OutputObject}
			byObject[o.OutputObject] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, item{i, o})
	}

	total := len(p.job.Outputs)
	done := 0
	results := p.outputs
	uploaded := map[string]bool{}

	for _, g := range groups {
		multi := len(g.items) > 1
		var variants []hlsutil.Variant
		for _, it := range g.items {
			o := it.out
			tpl, err := p.w.svc.ResolveTranscodeTemplate(ctx, p.job.TenantID, o)
			if err != nil {
				return nil, err
			}
			isHLS := ffmpeg.NormalizeFormat(tpl.Container.Format) == "hls"
			localOut := filepath.Join(p.outRoot, filepath.FromSlash(o.OutputObject))
			segPattern := ""
			resultKey := o.OutputObject
			if isHLS {
				segExt := ".ts"
				if tpl.MuxConfig != nil && (tpl.MuxConfig.SegmentType == "fmp4" || tpl.MuxConfig.SegmentType == "mp4") {
					segExt = ".m4s"
				}
				if multi {
					variant := o.Variant
					if variant == "" {
						variant = fmt.Sprintf("v%d", it.index+1)
					}
					vdir := path.Join(path.Dir(o.OutputObject),
						strings.TrimSuffix(path.Base(o.OutputObject), path.Ext(o.OutputObject))+"_"+variant)
					localOut = filepath.Join(p.outRoot, filepath.FromSlash(vdir), "index.m3u8")
					segPattern = filepath.Join(filepath.Dir(localOut), "%05d"+segExt)
					resultKey = vdir + "/index.m3u8"
				} else {
					segPattern = strings.TrimSuffix(localOut, filepath.Ext(localOut)) + "-%05d" + segExt
				}
			}
			if err := os.MkdirAll(filepath.Dir(localOut), 0o755); err != nil {
				return nil, err
			}

			p.setOutput(it.index, StateTranscoding, 0)

			outDir := filepath.Dir(localOut)
			before := listFiles(outDir)

			keyInfo := ""
			if tc := tpl.TransConfig; tc != nil && tc.Encryption != nil {
				keyInfo, err = p.writeKeyInfo(*tc.Encryption, localOut, it.index)
				if err != nil {
					return nil, err
				}
			}
			wmFiles := map[string]string{}
			for i, wm := range tpl.Watermarks {
				if !strings.EqualFold(wm.Type, "image") {
					continue
				}
				local, err := p.w.downloadFile(ctx, p.inStore, p.inBucket, wm.Content,
					filepath.Join(p.dir, "wm", fmt.Sprintf("%d-%s", i, path.Base(wm.Content))))
				if err != nil {
					return nil, fmt.Errorf("watermark image: %w", err)
				}
				wmFiles[wm.Content] = local
			}

			args, err := ffmpeg.BuildTranscodeArgs(tpl, ffmpeg.BuildOptions{
				Input: p.inputPath, Output: localOut, SegmentPattern: segPattern, KeyInfoFile: keyInfo,
				WatermarkFiles: wmFiles, Source: src, Progress: true,
			})
			if err != nil {
				return nil, fmt.Errorf("output %d: %w", it.index+1, err)
			}
			logf, err := p.logFile(fmt.Sprintf("ffmpeg-%d.log", it.index+1))
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(logf, "ffmpeg %s\n", strings.Join(args, " "))
			frac := 0.0
			transcodeStart := time.Now()
			runErr := p.w.runner.Run(ctx, args, logf, func(secs float64) {
				if duration <= 0 {
					return
				}
				f := secs / duration
				if f > 1 {
					f = 1
				}
				if f > frac {
					frac = f
					p.setOutput(it.index, StateTranscoding, int(frac*100))
					p.report(int((float64(done) + frac) / float64(total) * 100))
				}
			})
			logf.Close()
			p.w.observePhase(p.job, "transcode", transcodeStart)
			if runErr != nil {
				// Keep what the earlier outputs produced.
				p.setOutput(it.index, StateFail, p.outputs[it.index].Percent)
				return &JobResult{Outputs: p.outputs}, fmt.Errorf("output %d (%s): %w", it.index+1, o.OutputObject, runErr)
			}
			if _, err := os.Stat(localOut); err != nil {
				return nil, fmt.Errorf("output %d: ffmpeg produced no output file", it.index+1)
			}

			var size int64
			files := 0
			uploadStart := time.Now()
			for rel := range listFiles(outDir) {
				if before[rel] {
					continue
				}
				key := storage.JoinKey(p.job.OutputLocation, relSlash(p.outRoot, filepath.Join(outDir, filepath.FromSlash(rel))))
				if uploaded[key] {
					continue
				}
				info, err := p.upload(ctx, key, filepath.Join(outDir, filepath.FromSlash(rel)))
				if err != nil {
					return nil, err
				}
				uploaded[key] = true
				size += info.Size
				files++
			}

			p.w.observePhase(p.job, "upload", uploadStart)
			res := o
			res.State = StateSuccess
			res.Percent = 100
			res.Size = size
			res.Files = files
			res.Format = ffmpeg.NormalizeFormat(tpl.Container.Format)
			res.VariantObject = storage.JoinKey(p.job.OutputLocation, resultKey)
			codecs := ""
			if pr, err := p.w.runner.Probe(ctx, localOut); err == nil {
				fillOutputMetrics(&res, pr)
				codecs = ffmpeg.CodecsAttribute(pr)
			}
			if isHLS {
				// ffprobe reports the bitrate of the playlist itself for
				// HLS, not of the media: derive duration from the segment
				// list and the bitrate from the bytes actually produced.
				if raw, err := os.ReadFile(localOut); err == nil {
					if media := hlsutil.ParseMedia(raw); media.TotalDuration > 0 {
						res.Duration = round2(media.TotalDuration)
					}
				}
				res.Bitrate = 0
			}
			if res.Duration == 0 {
				res.Duration = duration
			}
			if res.Bitrate <= 0 && res.Duration > 0 {
				res.Bitrate = int64(float64(res.Size) * 8 / res.Duration)
			}
			results[it.index] = res
			p.outputs[it.index] = res
			p.setOutput(it.index, StateSuccess, 100)
			done++
			p.report(done * 100 / total)

			if multi {
				bandwidth := int(res.Bitrate)
				if bandwidth <= 0 && res.Duration > 0 {
					bandwidth = int(float64(res.Size) * 8 / res.Duration)
				}
				if bandwidth < 1 {
					bandwidth = 1
				}
				v := hlsutil.Variant{URI: relSlash(filepath.Dir(filepath.Join(p.outRoot, filepath.FromSlash(g.object))), localOut), Bandwidth: bandwidth, Codecs: codecs}
				if res.Width > 0 && res.Height > 0 {
					v.Resolution = fmt.Sprintf("%dx%d", res.Width, res.Height)
				}
				v.FrameRate = res.Fps
				variants = append(variants, v)
			}
		}
		if multi {
			masterKey := storage.JoinKey(p.job.OutputLocation, g.object)
			if _, err := p.uploadBytes(ctx, masterKey, hlsutil.BuildMaster(variants)); err != nil {
				return nil, err
			}
			for _, it := range g.items {
				results[it.index].MasterObject = masterKey
			}
		}
	}
	return &JobResult{Outputs: results}, nil
}

// writeKeyInfo materializes the AES-128 key next to the playlist and writes
// the ffmpeg key info file (URI, key path, IV).
func (p *processor) writeKeyInfo(enc ffmpeg.Encryption, localOut string, index int) (string, error) {
	key, err := base64.StdEncoding.DecodeString(enc.Key)
	if err != nil {
		return "", fmt.Errorf("encryption key is not valid base64: %w", err)
	}
	if len(key) != 16 {
		return "", fmt.Errorf("encryption key must be 16 bytes, got %d", len(key))
	}
	name := enc.KeyFile
	if name == "" {
		name = "enc.key"
	}
	if strings.Contains(name, "/") || strings.Contains(name, "\\") || name == "." || name == ".." {
		return "", fmt.Errorf("encryption KeyFile must be a plain file name")
	}
	keyPath := filepath.Join(filepath.Dir(localOut), name)
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		return "", err
	}
	infoPath := filepath.Join(p.dir, fmt.Sprintf("keyinfo-%d.txt", index+1))
	content := name + "\n" + keyPath + "\n" + enc.IV + "\n"
	if err := os.WriteFile(infoPath, []byte(content), 0o600); err != nil {
		return "", err
	}
	return infoPath, nil
}

func fillOutputMetrics(o *Output, pr *ffmpeg.ProbeResult) {
	o.Duration = round2(pr.Duration())
	if br, err := strconv.ParseInt(pr.Format.BitRate, 10, 64); err == nil && br > 0 {
		o.Bitrate = br
	} else if o.Duration > 0 {
		o.Bitrate = int64(float64(o.Size) * 8 / o.Duration)
	}
	if v := pr.Video(); v != nil {
		o.Width, o.Height = v.Width, v.Height
		o.Fps = round2(v.FPS())
		o.VideoCodec = canonicalVideoCodec(v.CodecName)
	}
	if a := pr.Audio(); a != nil {
		o.AudioCodec = canonicalAudioCodec(a.CodecName)
		if br, err := strconv.ParseInt(a.BitRate, 10, 64); err == nil {
			o.AudioBitrate = br
		}
	}
}

func canonicalVideoCodec(name string) string {
	switch strings.ToLower(name) {
	case "h264":
		return "H.264"
	case "hevc", "h265":
		return "H.265"
	case "vp9":
		return "VP9"
	case "vp8":
		return "VP8"
	case "av1":
		return "AV1"
	case "mpeg4":
		return "MPEG4"
	}
	return name
}

func canonicalAudioCodec(name string) string {
	switch strings.ToLower(name) {
	case "aac":
		return "AAC"
	case "mp3":
		return "MP3"
	case "ac3":
		return "AC3"
	case "opus":
		return "Opus"
	}
	return name
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// ---------------------------------------------------------------- snapshot

func (p *processor) snapshot(ctx context.Context) (*JobResult, error) {
	cfg := p.job.SnapshotConfig
	tpl, err := p.w.svc.ResolveSnapshotTemplate(ctx, p.job.TenantID, cfg)
	if err != nil {
		return nil, err
	}
	src, err := p.w.runner.Probe(ctx, p.inputPath)
	if err != nil {
		return nil, fmt.Errorf("probe input: %w", err)
	}
	if src.Video() == nil {
		return nil, fmt.Errorf("input has no video stream")
	}
	duration := src.Duration()
	start, end := tpl.StartTime, tpl.EndTime
	if end <= 0 || end > duration {
		end = duration
	}
	if start < 0 || start >= end {
		start = 0
	}
	span := end - start

	ext := "." + strings.ToLower(tpl.Format)
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	vf := snapshotFilter(tpl)
	logf, err := p.logFile("ffmpeg-snapshot.log")
	if err != nil {
		return nil, err
	}
	defer logf.Close()

	if strings.EqualFold(tpl.Type, "Sprite") {
		rows, cols := tpl.Rows, tpl.Cols
		interval := tpl.Interval
		count := 0
		if rows > 0 && cols > 0 {
			count = rows * cols
			if span > 0 {
				interval = span / float64(count)
			}
		} else {
			if interval <= 0 {
				interval = 1
			}
			count = int(math.Ceil(span/interval)) + 1
			if count > 100 {
				count = 100
			}
			cols = int(math.Ceil(math.Sqrt(float64(count))))
			rows = (count + cols - 1) / cols
		}
		cw, ch := tpl.Width, tpl.Height
		if cw == 0 {
			cw = 160
		}
		if ch == 0 {
			ch = 90
		}
		outRel := cfg.OutputObject
		if e := strings.ToLower(path.Ext(outRel)); e != ".jpg" && e != ".png" {
			outRel += ext
		}
		localOut := filepath.Join(p.outRoot, filepath.FromSlash(outRel))
		if err := os.MkdirAll(filepath.Dir(localOut), 0o755); err != nil {
			return nil, err
		}
		filter := fmt.Sprintf("fps=1/%s:start_time=%s,scale=%d:%d,tile=%dx%d",
			formatFloat(interval), formatFloat(start), cw, ch, cols, rows)
		args := []string{"-y", "-hide_banner", "-nostdin", "-loglevel", "error", "-i", p.inputPath,
			"-vf", filter, "-frames:v", "1"}
		if strings.HasSuffix(localOut, ".jpg") {
			args = append(args, "-q:v", "3")
		}
		args = append(args, localOut)
		fmt.Fprintf(logf, "ffmpeg %s\n", strings.Join(args, " "))
		if err := p.w.runner.Run(ctx, args, logf, nil); err != nil {
			return nil, err
		}
		if _, err := p.upload(ctx, storage.JoinKey(p.job.OutputLocation, outRel), localOut); err != nil {
			return nil, err
		}
		sprite := &SpriteResult{
			Object: storage.JoinKey(p.job.OutputLocation, outRel), Width: cols * cw, Height: rows * ch,
			Rows: rows, Cols: cols, Count: count, Interval: round2(interval), CellWidth: cw, CellHeight: ch,
			Frames: make([]SpriteFrame, 0, count),
		}
		for i := 0; i < count; i++ {
			sprite.Frames = append(sprite.Frames, SpriteFrame{
				ID: i + 1, Time: round2(start + float64(i)*interval), X: (i % cols) * cw, Y: (i / cols) * ch,
			})
		}
		p.report(100)
		return &JobResult{Sprite: sprite}, nil
	}

	// Normal snapshots.
	var times []float64
	switch {
	case len(tpl.Times) > 0:
		times = append(times, tpl.Times...)
	case tpl.Count > 0:
		for i := 0; i < tpl.Count; i++ {
			times = append(times, start+float64(i)*span/float64(tpl.Count))
		}
	default:
		for t := start; t < end && len(times) < 1000; t += tpl.Interval {
			times = append(times, t)
		}
	}
	if len(times) == 0 {
		times = []float64{start}
	}
	if len(times) > 1000 {
		return nil, fmt.Errorf("at most 1000 snapshots per job")
	}

	base := strings.TrimSuffix(cfg.OutputObject, path.Ext(cfg.OutputObject))
	if e := strings.ToLower(path.Ext(cfg.OutputObject)); e != ".jpg" && e != ".png" {
		base = cfg.OutputObject
	}
	snapshots := make([]Snapshot, 0, len(times))
	for i, t := range times {
		if t < 0 {
			t = 0
		}
		if duration > 0 && t > duration-0.05 {
			t = math.Max(0, duration-0.05)
		}
		rel := fmt.Sprintf("%s-%05d%s", base, i+1, ext)
		localOut := filepath.Join(p.outRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(localOut), 0o755); err != nil {
			return nil, err
		}
		args := []string{"-y", "-hide_banner", "-nostdin", "-loglevel", "error", "-ss", formatFloat(t),
			"-i", p.inputPath, "-frames:v", "1"}
		if vf != "" {
			args = append(args, "-vf", vf)
		}
		if ext == ".jpg" {
			args = append(args, "-q:v", "2")
		}
		args = append(args, localOut)
		fmt.Fprintf(logf, "ffmpeg %s\n", strings.Join(args, " "))
		if err := p.w.runner.Run(ctx, args, logf, nil); err != nil {
			return nil, fmt.Errorf("snapshot %d at %ss: %w", i+1, formatFloat(t), err)
		}
		key := storage.JoinKey(p.job.OutputLocation, rel)
		info, err := p.upload(ctx, key, localOut)
		if err != nil {
			return nil, err
		}
		snap := Snapshot{ID: i + 1, Object: key, Time: round2(t), Size: info.Size}
		if pr, err := p.w.runner.Probe(ctx, localOut); err == nil {
			if v := pr.Video(); v != nil {
				snap.Width, snap.Height = v.Width, v.Height
			}
		}
		snapshots = append(snapshots, snap)
		p.report((i + 1) * 100 / len(times))
	}
	return &JobResult{Snapshots: snapshots}, nil
}

func snapshotFilter(tpl ffmpeg.SnapshotTemplate) string {
	w, h := tpl.Width, tpl.Height
	stretch := strings.EqualFold(tpl.ScaleType, "stretch")
	switch {
	case w > 0 && h > 0:
		if stretch {
			return fmt.Sprintf("scale=%d:%d", w, h)
		}
		return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black", w, h, w, h)
	case w > 0:
		return fmt.Sprintf("scale=%d:-2", w)
	case h > 0:
		return fmt.Sprintf("scale=-2:%d", h)
	}
	return ""
}

func formatFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// ---------------------------------------------------------------- info / analysis

func (p *processor) mediaInfo(ctx context.Context) (*JobResult, error) {
	start := time.Now()
	pr, err := p.w.runner.Probe(ctx, p.inputPath)
	if err != nil {
		return nil, fmt.Errorf("probe input: %w", err)
	}
	p.w.observePhase(p.job, "probe", start)
	p.report(100)
	return &JobResult{MediaInfo: pr.ToMediaInfo()}, nil
}

func (p *processor) analysis(ctx context.Context) (*JobResult, error) {
	cfg := ffmpeg.AnalysisConfig{Scenes: true, Black: true, Silence: true, Loudness: true}
	if p.job.AnalysisConfig != nil {
		cfg = *p.job.AnalysisConfig
	}
	start := time.Now()
	res, err := p.w.runner.Analyze(ctx, p.inputPath, cfg)
	if err != nil {
		return nil, err
	}
	p.w.observePhase(p.job, "analyze", start)
	p.report(100)
	return &JobResult{Analysis: res}, nil
}
