// Command openvaas-edge-bench drives a running edge node with N
// concurrent connections for a fixed duration and prints one JSON
// object on stdout: requests, errors, requests per second, bytes per
// second and the p50/p90/p99/p999 latencies in milliseconds. It is a
// load generator, not a service: no configuration file and no signal
// handling beyond the default.
//
//	./bin/openvaas-edge-bench -url http://127.0.0.1:18082 \
//	  -host bench-plain.test -path /bench/seg-00.ts -concurrency 200 -duration 15s
//	./bin/openvaas-edge-bench -url http://127.0.0.1:18082 \
//	  -host bench-auth.test -path /bench/index.m3u8 -sign <play key> -duration 15s
//
// -url is the address to send to (its host is used as the Host header
// unless -host says otherwise). -path accepts a comma separated list
// and requests cycle through it, so one run can fill a cold cache with
// many different objects. -sign computes the auth_key of type a for
// -path with the formula of internal/vod/play.go (ts = now + 3000,
// rand bench, uid 1001), the same parameters scripts/bench-edge.sh
// warms the cache with.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/vod"
)

type headerFlags []string

func (h *headerFlags) String() string { return strings.Join(*h, ", ") }
func (h *headerFlags) Set(v string) error {
	*h = append(*h, v)
	return nil
}

// latencyMS carries the percentiles of one run in milliseconds.
type latencyMS struct {
	P50  float64 `json:"p50"`
	P90  float64 `json:"p90"`
	P99  float64 `json:"p99"`
	P999 float64 `json:"p999"`
}

// benchResult is the JSON object printed on stdout.
type benchResult struct {
	Requests          int64            `json:"requests"`
	Errors            int64            `json:"errors"`
	RequestsPerSecond float64          `json:"requests_per_second"`
	BytesPerSecond    float64          `json:"bytes_per_second"`
	DurationSeconds   float64          `json:"duration_seconds"`
	LatencyMS         latencyMS        `json:"latency_ms"`
	Statuses          map[string]int64 `json:"statuses"`
	Cache             map[string]int64 `json:"cache"`
}

func main() {
	urlFlag := flag.String("url", "http://127.0.0.1:8082", "address to send to, e.g. http://127.0.0.1:8082")
	hostFlag := flag.String("host", "", "Host header (default: the host of -url)")
	pathFlag := flag.String("path", "/", "request path; comma separated lists are cycled")
	concurrency := flag.Int("concurrency", 50, "concurrent connections")
	duration := flag.Duration("duration", 10*time.Second, "length of the run")
	sign := flag.String("sign", "", "compute an auth_key (type a) for -path with this play key")
	var headers headerFlags
	flag.Var(&headers, "header", "extra request header, \"Name: value\"; may be repeated")
	flag.Parse()

	if *concurrency < 1 {
		fatal("concurrency must be at least 1")
	}
	if *duration <= 0 {
		fatal("duration must be positive")
	}
	baseURL := strings.TrimRight(*urlFlag, "/")
	if baseURL == "" {
		fatal("url must not be empty")
	}
	host := *hostFlag
	if host == "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Hostname() == "" {
			fatal("cannot read the host of -url: %v", err)
		}
		host = u.Host
	}
	paths := strings.Split(*pathFlag, ",")
	for i, p := range paths {
		paths[i] = strings.TrimSpace(p)
		if paths[i] == "" || !strings.HasPrefix(paths[i], "/") {
			fatal("path %q must start with /", paths[i])
		}
	}

	// One signature per path: the signed path is part of the
	// auth_key, so a list of paths needs a list of signatures.
	queries := make([]string, len(paths))
	for i, p := range paths {
		if *sign != "" {
			ak := vod.AuthKey(vod.AuthTypeA, p, *sign, time.Now().Add(3000*time.Second).Unix(), "bench", "1001")
			queries[i] = "?auth_key=" + ak
		}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = *concurrency
	transport.MaxIdleConns = *concurrency * len(paths)
	client := &http.Client{Transport: transport, Timeout: 60 * time.Second}

	request, err := http.NewRequest(http.MethodGet, baseURL, nil)
	if err != nil {
		fatal("build request: %v", err)
	}
	request.Host = host
	for _, h := range headers {
		name, value, found := strings.Cut(h, ":")
		if !found {
			fatal("header %q must be \"Name: value\"", h)
		}
		request.Header.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}

	var (
		requests, errors, bytes int64
		mu                      sync.Mutex
		statuses                = map[string]int64{}
		cache                   = map[string]int64{}
		latencies               []float64
	)
	deadline := time.Now().Add(*duration)
	start := time.Now()

	var wg sync.WaitGroup
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			var local []float64
			for i := 0; deadline.After(time.Now()); i++ {
				p := (w + i) % len(paths)
				req := request.Clone(request.Context())
				req.URL.Path = paths[p]
				req.URL.RawQuery = strings.TrimPrefix(queries[p], "?")
				began := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					atomic.AddInt64(&errors, 1)
					local = append(local, time.Since(began).Seconds())
					time.Sleep(50 * time.Millisecond)
					continue
				}
				n, _ := io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				local = append(local, time.Since(began).Seconds())
				atomic.AddInt64(&requests, 1)
				atomic.AddInt64(&bytes, n)
				if resp.StatusCode >= 400 {
					atomic.AddInt64(&errors, 1)
				}
				mu.Lock()
				statuses[fmt.Sprint(resp.StatusCode)]++
				xc := resp.Header.Get("X-Cache")
				if xc == "" {
					xc = "-"
				}
				cache[xc]++
				mu.Unlock()
			}
			mu.Lock()
			latencies = append(latencies, local...)
			mu.Unlock()
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start)

	out := benchResult{
		Requests:          atomic.LoadInt64(&requests),
		Errors:            atomic.LoadInt64(&errors),
		RequestsPerSecond: float64(atomic.LoadInt64(&requests)) / elapsed.Seconds(),
		BytesPerSecond:    float64(atomic.LoadInt64(&bytes)) / elapsed.Seconds(),
		DurationSeconds:   elapsed.Seconds(),
		Statuses:          statuses,
		Cache:             cache,
	}
	sort.Float64s(latencies)
	out.LatencyMS = latencyMS{
		P50:  percentile(latencies, 0.50),
		P90:  percentile(latencies, 0.90),
		P99:  percentile(latencies, 0.99),
		P999: percentile(latencies, 0.999),
	}
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(out); err != nil {
		fatal("encode result: %v", err)
	}
}

// percentile returns the p value of a sorted latency slice (nearest
// rank) in milliseconds.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p * float64(len(sorted))))
	if idx < 1 {
		idx = 1
	}
	if idx > len(sorted) {
		idx = len(sorted)
	}
	return sorted[idx-1] * 1000
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "openvaas-edge-bench: "+format+"\n", args...)
	os.Exit(2)
}
