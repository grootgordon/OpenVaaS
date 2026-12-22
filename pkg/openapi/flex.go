package openapi

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// FlexInt64 is an integer that accepts both JSON numbers and quoted numbers
// ("123"), which Alibaba Cloud APIs use interchangeably.
type FlexInt64 int64

func (f *FlexInt64) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*f = FlexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = FlexInt64(v)
	return nil
}

func (f FlexInt64) MarshalJSON() ([]byte, error) { return json.Marshal(int64(f)) }

// Int64 returns the value as a plain int64.
func (f FlexInt64) Int64() int64 { return int64(f) }
