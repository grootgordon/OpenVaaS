// Command smoke runs the SDK smoke test against a running OpenMPS:
// create a pipeline with a callback, submit a media information job, wait
// for the signed callback (verified with the SDK) and poll the job.
//
//	OPENVAAS_MPS_ENDPOINT=http://127.0.0.1:8090 \
//	OPENVAAS_ACCESS_KEY_ID=openvaas-demo OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret \
//	go run ./cmd/smoke
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	openvaas "github.com/grootgordon/OpenVaaS/sdk/go"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("OK: submit -> query -> callback (signature verified)")
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cfg := openvaas.Config{}
	client := openvaas.NewMPSClient(cfg)
	if os.Getenv(openvaas.EnvVODEndpoint) != "" {
		vod := openvaas.NewVODClient(cfg)
		ticket, err := vod.CreateUploadVideo(ctx, &openvaas.CreateUploadVideoRequest{FileName: "go.mp4"})
		if err != nil {
			return fmt.Errorf("CreateUploadVideo: %w", err)
		}
		info, err := vod.GetVideoInfo(ctx, &openvaas.GetVideoInfoRequest{VideoId: ticket.VideoId})
		if err != nil {
			return fmt.Errorf("GetVideoInfo: %w", err)
		}
		if ticket.VideoId == "" || info.Video.VideoId != ticket.VideoId {
			return fmt.Errorf("VOD video ID mismatch")
		}
	}
	bucket, object := env("OPENVAAS_SMOKE_BUCKET", "mps-1001"), env("OPENVAAS_SMOKE_OBJECT", "input/sample.mp4")

	// 1. A callback receiver.
	const secret = "smoke-secret"
	callbacks := make(chan []byte, 4)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !openvaas.VerifyCallback(r.Header, body, secret) {
			http.Error(w, "bad signature", http.StatusForbidden)
			return
		}
		select {
		case callbacks <- body:
		default:
		}
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	// 2. A pipeline that notifies the receiver.
	pipe, err := client.AddPipeline(ctx, &openvaas.AddPipelineRequest{
		Name: fmt.Sprintf("sdk-smoke-go-%d", time.Now().UnixNano()),
		NotifyConfig: openvaas.NotifyConfig{
			Type: "Webhook", URL: "http://" + ln.Addr().String() + "/callback", Secret: secret,
			Events: []string{"MediaInfoComplete"},
		},
	})
	if err != nil {
		return fmt.Errorf("AddPipeline: %w", err)
	}

	// 3. Submit. (Ids are strings in responses and integers in requests.)
	pipelineID, err := strconv.ParseInt(pipe.Pipeline.PipelineId, 10, 64)
	if err != nil {
		return fmt.Errorf("pipeline id %q: %w", pipe.Pipeline.PipelineId, err)
	}
	job, err := client.SubmitMediaInfoJob(ctx, &openvaas.SubmitMediaInfoJobRequest{
		Input: openvaas.Input{Bucket: bucket, Object: object}, PipelineId: pipelineID,
	})
	if err != nil {
		return fmt.Errorf("SubmitMediaInfoJob: %w", err)
	}
	jobID := job.Job.JobId

	// 4. The signed callback arrives and verifies.
	select {
	case body := <-callbacks:
		var payload struct {
			Events []struct {
				EventType string `json:"EventType"`
				JobID     string `json:"JobId"`
				State     string `json:"State"`
			} `json:"Events"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || len(payload.Events) == 0 {
			return fmt.Errorf("unexpected callback payload: %s", body)
		}
		ev := payload.Events[0]
		if ev.EventType != "MediaInfoComplete" || ev.JobID != jobID || ev.State != "Success" {
			return fmt.Errorf("unexpected callback event: %+v", ev)
		}
	case <-ctx.Done():
		return fmt.Errorf("no callback for job %s", jobID)
	}

	// 5. Polling agrees.
	done, err := client.WaitJob(ctx, jobID, openvaas.WaitOptions{Interval: 200 * time.Millisecond})
	if err != nil {
		return fmt.Errorf("WaitJob: %w", err)
	}
	if done.State != "Success" || done.MediaInfo == nil {
		return fmt.Errorf("job %s: state %s", jobID, done.State)
	}
	return nil
}
