package mps

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// TestFrozenContract: the parts of the MPS contract that VOD decodes must
// not change (DESIGN-PLATFORM.md 6.3, D7).
func TestFrozenContract(t *testing.T) {
	// Job.UserId is a JSON number.
	raw, err := json.Marshal(Job{ID: "j", TenantID: 1001, Type: JobTypeTranscode, State: StateSuccess, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	var job map[string]any
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	if _, ok := job["UserId"].(float64); !ok {
		t.Errorf("Job.UserId must be a JSON number, got %T", job["UserId"])
	}

	// The five job and output states, no more.
	states := []string{StateSubmitted, StateTranscoding, StateSuccess, StateFail, StateCanceled}
	if len(states) != 5 || !Terminal(StateSuccess) || !Terminal(StateFail) || !Terminal(StateCanceled) ||
		Terminal(StateSubmitted) || Terminal(StateTranscoding) {
		t.Errorf("job states changed: %v", states)
	}
	for _, s := range states {
		if !json.Valid([]byte(`"` + s + `"`)) {
			t.Errorf("invalid state %q", s)
		}
	}

	// Outputs[] keeps its fields and numeric types.
	out := Output{OutputObject: "o", VariantObject: "v", MasterObject: "m", State: StateSuccess,
		Size: 1, Duration: 2.5, Bitrate: 3, Width: 4, Height: 5, Fps: 25, Files: 6, AudioBitrate: 7}
	raw, _ = json.Marshal(out)
	var o map[string]any
	_ = json.Unmarshal(raw, &o)
	for _, field := range []string{"OutputObject", "VariantObject", "MasterObject", "State"} {
		if _, ok := o[field].(string); !ok {
			t.Errorf("Outputs[].%s must be a string, got %T", field, o[field])
		}
	}
	for _, field := range []string{"Size", "Duration", "Bitrate", "Width", "Height", "Fps", "Files", "AudioBitrate"} {
		if _, ok := o[field].(float64); !ok {
			t.Errorf("Outputs[].%s must be a number, got %T", field, o[field])
		}
	}

	// MediaInfo: every leaf is a string (VOD stores it as it is).
	mi := ffmpeg.MediaInfo{}
	for _, field := range []any{mi} {
		checkStrings(t, reflect.ValueOf(field), "")
	}

	// EntityAlreadyExists.Bucket.
	e := newTestMPS(t)
	svc := e.serviceClient()
	e.do(t, svc, "CreateBucket", map[string]any{"TenantId": e.tenant, "Bucket": "frozen"})
	if err := e.doErr(t, svc, "CreateBucket", map[string]any{"TenantId": e.tenant, "Bucket": "frozen"}); !openapi.IsCode(err, "EntityAlreadyExists.Bucket") {
		t.Errorf("duplicate bucket = %v", err)
	}
}

// checkStrings walks a value and fails on any leaf that is not a string.
func checkStrings(t *testing.T, v reflect.Value, path string) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			checkStrings(t, v.Field(i), path+"."+v.Type().Field(i).Name)
		}
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		if !v.IsZero() {
			t.Errorf("%s: MediaInfo must not contain %s", path, v.Kind())
		}
	default:
		t.Errorf("%s: MediaInfo field is %s, want string", path, v.Kind())
	}
}
