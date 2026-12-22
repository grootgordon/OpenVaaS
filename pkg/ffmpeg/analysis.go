package ffmpeg

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// AnalysisConfig selects which detectors run in an Analysis job.
type AnalysisConfig struct {
	Scenes   bool `json:"Scenes"`
	Black    bool `json:"Black"`
	Silence  bool `json:"Silence"`
	Loudness bool `json:"Loudness"`
}

// Segment is a time range in seconds.
type Segment struct {
	Start    float64 `json:"Start"`
	End      float64 `json:"End"`
	Duration float64 `json:"Duration"`
}

// Scene is a detected scene with the score of the cut that starts it.
type Scene struct {
	Start float64 `json:"Start"`
	End   float64 `json:"End"`
	Score float64 `json:"Score"`
}

// Loudness holds EBU R128 loudness measurements.
type Loudness struct {
	IntegratedLUFS float64 `json:"IntegratedLUFS"`
	LRA            float64 `json:"LRA"`
	TruePeakDBFS   float64 `json:"TruePeakDBFS"`
}

// AnalysisResult is the output of an Analysis job.
type AnalysisResult struct {
	Duration        float64   `json:"Duration"`
	Scenes          []Scene   `json:"Scenes"`
	BlackSegments   []Segment `json:"BlackSegments"`
	SilenceSegments []Segment `json:"SilenceSegments"`
	Loudness        *Loudness `json:"Loudness,omitempty"`
}

var (
	reSceneTime  = regexp.MustCompile(`pts_time:([0-9.]+)`)
	reSceneScore = regexp.MustCompile(`lavfi\.scene_score=([0-9.]+)`)
	reBlack      = regexp.MustCompile(`black_start:([0-9.]+) black_end:([0-9.]+) black_duration:([0-9.]+)`)
	reSilStart   = regexp.MustCompile(`silence_start: (-?[0-9.]+)`)
	reSilEnd     = regexp.MustCompile(`silence_end: ([0-9.]+) \| silence_duration: ([0-9.]+)`)
	reIntegrated = regexp.MustCompile(`^\s+I:\s+(-?[0-9.]+) LUFS`)
	reLRA        = regexp.MustCompile(`^\s+LRA:\s+(-?[0-9.]+) LU`)
	rePeak       = regexp.MustCompile(`^\s+Peak:\s+(-?[0-9.]+) dBFS`)
)

func num(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// Analyze runs scene, black frame, silence and loudness detection in a
// single decode pass.
func (r *Runner) Analyze(ctx context.Context, path string, cfg AnalysisConfig) (*AnalysisResult, error) {
	if !cfg.Scenes && !cfg.Black && !cfg.Silence && !cfg.Loudness {
		cfg = AnalysisConfig{Scenes: true, Black: true, Silence: true, Loudness: true}
	}
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-i", path}
	var vf, af []string
	if cfg.Black {
		vf = append(vf, "blackdetect=d=0.5:pix_th=0.10")
	}
	if cfg.Scenes {
		vf = append(vf, "select='gt(scene,0.4)'", "showinfo")
	}
	if cfg.Silence {
		af = append(af, "silencedetect=n=-50dB:d=0.5")
	}
	if cfg.Loudness {
		af = append(af, "ebur128=peak=true")
	}
	if len(vf) > 0 {
		args = append(args, "-vf", strings.Join(vf, ","))
	}
	if len(af) > 0 {
		args = append(args, "-af", strings.Join(af, ","))
	}
	args = append(args, "-f", "null", "-")

	cmd := exec.CommandContext(ctx, r.FFmpeg, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, &ExecError{Tool: "ffmpeg", Args: args, ExitCode: -1, Err: err}
	}

	res := &AnalysisResult{Scenes: []Scene{}, BlackSegments: []Segment{}, SilenceSegments: []Segment{}}
	type cut struct {
		t     float64
		score float64
	}
	var cuts []cut
	var silStart float64 = -1
	inSummary := false
	loud := &Loudness{}
	sc := bufio.NewScanner(stderr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	// Keep the tail of ffmpeg's output: it explains the failure.
	var tail []string
	for sc.Scan() {
		line := sc.Text()
		if len(tail) >= 40 {
			tail = tail[1:]
		}
		tail = append(tail, line)
		switch {
		case cfg.Black && reBlack.MatchString(line):
			m := reBlack.FindStringSubmatch(line)
			res.BlackSegments = append(res.BlackSegments, Segment{Start: num(m[1]), End: num(m[2]), Duration: num(m[3])})
		case cfg.Scenes && strings.Contains(line, "Parsed_showinfo") && reSceneTime.MatchString(line):
			m := reSceneTime.FindStringSubmatch(line)
			c := cut{t: num(m[1])}
			if sm := reSceneScore.FindStringSubmatch(line); sm != nil {
				c.score = num(sm[1])
			}
			cuts = append(cuts, c)
		case cfg.Silence && reSilEnd.MatchString(line):
			m := reSilEnd.FindStringSubmatch(line)
			start := silStart
			if start < 0 {
				start = num(m[1]) - num(m[2])
			}
			res.SilenceSegments = append(res.SilenceSegments, Segment{Start: start, End: num(m[1]), Duration: num(m[2])})
			silStart = -1
		case cfg.Silence && reSilStart.MatchString(line):
			silStart = num(reSilStart.FindStringSubmatch(line)[1])
		}
		if cfg.Loudness {
			if strings.Contains(line, "Summary:") {
				inSummary = true
				continue
			}
			if inSummary {
				switch {
				case reIntegrated.MatchString(line):
					loud.IntegratedLUFS = num(reIntegrated.FindStringSubmatch(line)[1])
				case reLRA.MatchString(line):
					loud.LRA = num(reLRA.FindStringSubmatch(line)[1])
				case rePeak.MatchString(line):
					loud.TruePeakDBFS = num(rePeak.FindStringSubmatch(line)[1])
				}
			}
		}
	}
	waitErr := cmd.Wait()
	if waitErr != nil && ctx.Err() == nil {
		// Keep the real exit code: a source ffmpeg cannot read exits with
		// code 1 and must not be retried, while a crash or a signal is.
		code := -1
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			code = exitErr.ExitCode()
		}
		return nil, &ExecError{Tool: "ffmpeg", Args: args, ExitCode: code, Stderr: strings.Join(tail, "\n"),
			Err: fmt.Errorf("analysis failed: %w", waitErr)}
	}

	probe, err := r.Probe(ctx, path)
	if err != nil {
		return nil, err
	}
	res.Duration = probe.Duration()
	if len(cuts) > 0 {
		prev := 0.0
		for _, c := range cuts {
			if c.t > prev {
				res.Scenes = append(res.Scenes, Scene{Start: prev, End: c.t, Score: c.score})
				prev = c.t
			}
		}
		if res.Duration > prev {
			res.Scenes = append(res.Scenes, Scene{Start: prev, End: res.Duration})
		}
	}
	if cfg.Loudness && (loud.IntegratedLUFS != 0 || loud.LRA != 0 || loud.TruePeakDBFS != 0) {
		res.Loudness = loud
	}
	return res, nil
}
