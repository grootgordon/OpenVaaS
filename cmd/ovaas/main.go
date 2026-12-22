// Command ovaas is a small command line client for the OpenVaaS OpenAPI.
// It signs requests with the Alibaba Cloud V1 signature, so it can talk to
// both OpenVaaS and compatible services.
//
//	ovaas --ak <id> --sk <secret> GetVideoInfo --VideoId <id>
//	ovaas upload ./movie.mp4 --Title "My movie" --TemplateGroupId 1
//	ovaas play <videoId> --auth
//	ovaas wait <videoId>
//	ovaas mps SubmitMediaInfoJob --Input.Bucket media --Input.Object src/movie.mp4
//	ovaas mps wait <jobId>
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

const defaultVersion = "2017-03-21"

func main() {
	endpoint := flag.String("endpoint", envOr("OPENVAAS_ENDPOINT", "http://127.0.0.1:8080"), "OpenAPI endpoint")
	ak := flag.String("ak", "", "access key id (env OPENVAAS_ACCESS_KEY_ID)")
	sk := flag.String("sk", "", "access key secret (env OPENVAAS_ACCESS_KEY_SECRET)")
	version := flag.String("version", defaultVersion, "API version")
	jsonParams := flag.String("json", "", "JSON object with request parameters (merged with --Name value flags)")
	pretty := flag.Bool("pretty", true, "pretty print JSON output")
	timeout := flag.Duration("timeout", 2*time.Minute, "request timeout for a single API call")
	flag.Usage = usage
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 || args[0] == "help" {
		usage()
		return
	}
	if *ak == "" {
		*ak = os.Getenv("OPENVAAS_ACCESS_KEY_ID")
	}
	if *sk == "" {
		*sk = os.Getenv("OPENVAAS_ACCESS_KEY_SECRET")
	}
	if *ak == "" || *sk == "" {
		fail("access key is required: pass --ak/--sk or set OPENVAAS_ACCESS_KEY_ID / OPENVAAS_ACCESS_KEY_SECRET")
	}
	client := openapi.NewClient(*endpoint, *ak, *sk, *version)
	client.HTTP = &http.Client{Timeout: *timeout}

	ctx := context.Background()
	cmd, rest := args[0], args[1:]

	// "ovaas mps ..." talks to OpenMPS: the endpoint and the version
	// default to MPS unless they were given explicitly.
	isMPS := cmd == "mps"
	if isMPS {
		explicit := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
		mpsEndpoint := envOr("OPENVAAS_MPS_ENDPOINT", "http://127.0.0.1:8090")
		mpsVersion := "2014-06-18"
		if !explicit["endpoint"] {
			*endpoint = mpsEndpoint
		}
		if !explicit["version"] {
			*version = mpsVersion
		}
		client = openapi.NewClient(*endpoint, *ak, *sk, *version)
		client.HTTP = &http.Client{Timeout: *timeout}
		if len(rest) == 0 || rest[0] == "help" {
			fail("usage: ovaas mps <Action> [--Param value ...] | ovaas mps wait <jobId> [--poll 2s] [--max 30m]")
		}
		cmd, rest = rest[0], rest[1:]
	}

	params, err := parseParams(rest, *jsonParams)
	if err != nil {
		fail("%v", err)
	}

	var result any
	switch {
	case isMPS && cmd == "wait":
		result, err = cmdMPSWait(ctx, client, rest)
	case cmd == "upload":
		result, err = cmdUpload(ctx, client, *endpoint, rest, params)
	case cmd == "play":
		result, err = cmdPlay(ctx, client, *endpoint, rest, params)
	case cmd == "wait":
		result, err = cmdWait(ctx, client, rest, params)
	default:
		result, err = client.Do(ctx, cmd, params)
	}
	if err != nil {
		failAPI(err)
	}
	printJSON(result, *pretty)
}

func usage() {
	fmt.Fprintf(os.Stderr, `ovaas - OpenVaaS command line client

Usage:
  ovaas [flags] <Action> [--Param value ...] [--Param2=value ...]
  ovaas [flags] upload <file> [--Title ...] [--TemplateGroupId ...] [--CategoryId ...]
  ovaas [flags] play <videoId> [--PlayDomain ...] [--auth]
  ovaas [flags] wait <videoId> [--TemplateGroupId ...] [--poll 2s] [--max 30m]
  ovaas [flags] mps <Action> [--Param value ...]      (OpenMPS: endpoint and version default to MPS)
  ovaas [flags] mps wait <jobId> [--poll 2s] [--max 30m]

Flags:
`)
	flag.PrintDefaults()
	fmt.Fprintf(os.Stderr, `
Any --Name value pair after the action is sent as a request parameter.
Complex parameters can be passed as JSON with --json '{"Outputs":[...]}'.
`)
}

// cmdMPSWait polls QueryJob until the job reaches a terminal state.
func cmdMPSWait(ctx context.Context, client *openapi.Client, args []string) (any, error) {
	jobID := positional(args)
	if jobID == "" {
		return nil, fmt.Errorf("usage: ovaas mps wait <jobId> [--poll 2s] [--max 30m]")
	}
	poll, err := time.ParseDuration(flagValue(args, "poll", "2s"))
	if err != nil {
		return nil, fmt.Errorf("--poll is not a duration: %w", err)
	}
	max, err := time.ParseDuration(flagValue(args, "max", "30m"))
	if err != nil {
		return nil, fmt.Errorf("--max is not a duration: %w", err)
	}
	deadline := time.Now().Add(max)
	for {
		out, err := client.Do(ctx, "QueryJob", map[string]any{"JobId": jobID})
		if err != nil {
			return nil, err
		}
		job, _ := out["Job"].(map[string]any)
		switch job["State"] {
		case "Success", "Fail", "Canceled":
			return job, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("job %s did not finish within %s", jobID, max)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func fail(format string, args ...any) {
	failAPI(fmt.Errorf(format, args...))
}

// failAPI prints an error as JSON, keeping the code and HTTP status of
// OpenAPI errors returned by the server.
func failAPI(err error) {
	e := openapi.AsError(err)
	raw, _ := json.Marshal(map[string]any{"Code": e.Code, "Message": e.Message, "HTTPStatus": e.HTTPStatus})
	fmt.Fprintln(os.Stderr, string(raw))
	os.Exit(1)
}

func printJSON(v any, pretty bool) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		fail("failed to encode output: %v", err)
	}
	_, _ = os.Stdout.Write(buf.Bytes())
}

// parseParams turns "--Name value" / "--Name=value" arguments into request
// parameters and merges an optional JSON object.
func parseParams(args []string, jsonParams string) (map[string]any, error) {
	params := map[string]any{}
	if jsonParams != "" {
		if err := json.Unmarshal([]byte(jsonParams), &params); err != nil {
			return nil, fmt.Errorf("--json is not a valid JSON object: %w", err)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			continue
		}
		name := a[2:]
		if name == "" {
			continue
		}
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			params[name[:eq]] = name[eq+1:]
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			params[name] = args[i+1]
			i++
			continue
		}
		params[name] = "true"
	}
	return params, nil
}

// positional returns the first non-flag argument.
func positional(args []string) string {
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "--") {
			if !strings.Contains(args[i], "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
			}
			continue
		}
		return args[i]
	}
	return ""
}

// flagValue returns the value of --name. A flag without a following value
// (it is last, or the next argument is another flag) is a boolean switch
// and yields "true".
func flagValue(args []string, name, def string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--"+name {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				return args[i+1]
			}
			return "true"
		}
		if strings.HasPrefix(args[i], "--"+name+"=") {
			return args[i][len(name)+3:]
		}
	}
	return def
}

func decodeB64JSON(s string) (map[string]any, error) {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	err = json.Unmarshal(raw, &m)
	return m, err
}

func cmdUpload(ctx context.Context, client *openapi.Client, endpoint string, args []string, params map[string]any) (any, error) {
	file := positional(args)
	if file == "" {
		return nil, fmt.Errorf("upload requires a file path")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if params["FileName"] == nil {
		params["FileName"] = filepath.Base(file)
	}
	if params["Title"] == nil {
		params["Title"] = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}
	params["FileSize"] = strconv.FormatInt(st.Size(), 10)

	ticket, err := client.Do(ctx, "CreateUploadVideo", params)
	if err != nil {
		return nil, err
	}
	addr, err := decodeB64JSON(ticket["UploadAddress"].(string))
	if err != nil {
		return nil, fmt.Errorf("invalid UploadAddress: %w", err)
	}
	auth, err := decodeB64JSON(ticket["UploadAuth"].(string))
	if err != nil {
		return nil, fmt.Errorf("invalid UploadAuth: %w", err)
	}
	videoID, _ := ticket["VideoId"].(string)
	uploadURL := fmt.Sprintf("%v/video/%s", addr["Endpoint"], videoID)

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, f)
	if err != nil {
		return nil, err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Upload-Token", fmt.Sprint(auth["UploadToken"]))
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upload failed with HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var upload map[string]any
	_ = json.Unmarshal(body, &upload)
	return map[string]any{
		"VideoId": videoID, "Size": st.Size(), "Upload": upload,
		"Next": "ovaas wait " + videoID + "  |  ovaas play " + videoID,
	}, nil
}

func cmdPlay(ctx context.Context, client *openapi.Client, endpoint string, args []string, params map[string]any) (any, error) {
	videoID := positional(args)
	if videoID == "" {
		return nil, fmt.Errorf("play requires a video id")
	}
	if params["VideoId"] == nil {
		params["VideoId"] = videoID
	}
	if flagValue(args, "auth", "") != "" {
		auth, err := client.Do(ctx, "GetVideoPlayAuth", params)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"VideoId": videoID, "PlayAuth": auth["PlayAuth"],
			"PlayerURL": strings.TrimRight(endpoint, "/") + "/play#playauth=" + url.QueryEscape(fmt.Sprint(auth["PlayAuth"])),
		}, nil
	}
	return client.Do(ctx, "GetPlayInfo", params)
}

func cmdWait(ctx context.Context, client *openapi.Client, args []string, params map[string]any) (any, error) {
	videoID := positional(args)
	if videoID == "" {
		return nil, fmt.Errorf("wait requires a video id")
	}
	poll := 2 * time.Second
	if v := flagValue(args, "poll", ""); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			poll = d
		}
	}
	max := 30 * time.Minute
	if v := flagValue(args, "max", ""); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			max = d
		}
	}
	if group := flagValue(args, "TemplateGroupId", ""); group != "" {
		if _, err := client.Do(ctx, "SubmitTranscodeJobs", map[string]any{"VideoId": videoID, "TemplateGroupId": group}); err != nil {
			return nil, err
		}
	}
	deadline := time.Now().Add(max)
	for {
		res, err := client.Do(ctx, "ListTranscodeTask", map[string]any{"VideoId": videoID, "PageSize": "1"})
		if err != nil {
			return nil, err
		}
		list, _ := res["TranscodeTaskList"].([]any)
		if len(list) > 0 {
			task := list[0].(map[string]any)
			switch task["Status"] {
			case "success":
				info, err := client.Do(ctx, "GetVideoInfo", map[string]any{"VideoId": videoID})
				if err != nil {
					return nil, err
				}
				return map[string]any{"VideoId": videoID, "Status": "success", "Task": task, "Video": info["Video"]}, nil
			case "fail", "canceled":
				return nil, fmt.Errorf("transcode task %v %v: %v %v", task["TaskId"], task["Status"], task["ErrorCode"], task["ErrorMessage"])
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for transcode of %s", videoID)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}
