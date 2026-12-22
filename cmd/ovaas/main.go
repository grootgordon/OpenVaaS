// Command ovaas is a small command line client for the OpenVaaS OpenAPI.
// It signs requests with the Alibaba Cloud V1 signature, so it can talk to
// both OpenVaaS and compatible services.
//
//	ovaas --ak <id> --sk <secret> GetVideoInfo --VideoId <id>
//	ovaas upload ./movie.mp4 --Title "My movie" --TemplateGroupId 1
//	ovaas play <videoId> --auth
//	ovaas wait <videoId>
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
	ak := flag.String("ak", os.Getenv("OPENVAAS_ACCESS_KEY_ID"), "access key id (env OPENVAAS_ACCESS_KEY_ID)")
	sk := flag.String("sk", os.Getenv("OPENVAAS_ACCESS_KEY_SECRET"), "access key secret (env OPENVAAS_ACCESS_KEY_SECRET)")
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
	if *ak == "" || *sk == "" {
		fail("access key is required: pass --ak/--sk or set OPENVAAS_ACCESS_KEY_ID / OPENVAAS_ACCESS_KEY_SECRET")
	}
	client := openapi.NewClient(*endpoint, *ak, *sk, *version)
	client.HTTP = &http.Client{Timeout: *timeout}

	ctx := context.Background()
	cmd, rest := args[0], args[1:]
	params, err := parseParams(rest, *jsonParams)
	if err != nil {
		fail("%v", err)
	}

	var result any
	switch cmd {
	case "upload":
		result, err = cmdUpload(ctx, client, *endpoint, rest, params)
	case "play":
		result, err = cmdPlay(ctx, client, *endpoint, rest, params)
	case "wait":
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

Flags:
`)
	flag.PrintDefaults()
	fmt.Fprintf(os.Stderr, `
Any --Name value pair after the action is sent as a request parameter.
Complex parameters can be passed as JSON with --json '{"Outputs":[...]}'.
`)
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
	uploadURL := fmt.Sprintf("%v/video/%s?token=%s", addr["Endpoint"], videoID, url.QueryEscape(fmt.Sprint(auth["UploadToken"])))

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, f)
	if err != nil {
		return nil, err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := (&http.Client{Timeout: 0}).Do(req)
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
			"PlayerURL": strings.TrimRight(endpoint, "/") + "/play?playauth=" + url.QueryEscape(fmt.Sprint(auth["PlayAuth"])),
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
