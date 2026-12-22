package mps

import (
	"strings"
)

// CapabilityConfig maps the container labels a platform puts on worker
// containers to a capability class (DESIGN-PLATFORM.md 7.4/7.8). Nothing is
// hard coded: which label is read, which values mean "GPU worker" and how a
// GPU spec becomes a class name are all configuration, so a new GPU spec
// shows up as a new class without a code change.
//
// The platform either lets the worker read its own labels or injects the
// value as an environment variable; the second form is what this package
// uses (LabelEnv).
type CapabilityConfig struct {
	// LabelKey documents which label the value comes from. It is not read
	// by the code; it is here so the configuration says what is mapped.
	LabelKey string `yaml:"label_key"`
	// LabelEnv is the environment variable carrying the label value.
	LabelEnv string `yaml:"label_env"`
	// GPUValues are exact label values that mark a GPU worker without a
	// spec (for example "gpu").
	GPUValues []string `yaml:"gpu_values"`
	// GPUPrefixes are label value prefixes that mark a GPU worker; the rest
	// of the value is the spec (for example "gpu-a10" -> spec "a10").
	GPUPrefixes []string `yaml:"gpu_prefixes"`
	// ClassTemplate turns a spec into a class name; "{spec}" is replaced.
	ClassTemplate string `yaml:"class_template"`
	// DefaultClass is used when no label value is present.
	DefaultClass string `yaml:"default_class"`
}

func (c *CapabilityConfig) applyDefaults() {
	if c.LabelEnv == "" {
		c.LabelEnv = "OPENVAAS_WORKER_CAPABILITY"
	}
	if c.ClassTemplate == "" {
		c.ClassTemplate = "gpu-{spec}"
	}
	if c.DefaultClass == "" {
		c.DefaultClass = DefaultCapabilityClass
	}
	if len(c.GPUPrefixes) == 0 && len(c.GPUValues) == 0 {
		c.GPUPrefixes = []string{"gpu-"}
		c.GPUValues = []string{"gpu"}
	}
}

// Resolve returns the capability class and GPU spec of a worker from the
// label value in the environment. With no label value the worker is an
// ordinary CPU worker.
func (c *CapabilityConfig) Resolve(getenv func(string) string) (class, gpuSpec string) {
	c.applyDefaults()
	v := strings.TrimSpace(getenv(c.LabelEnv))
	if v == "" {
		return c.DefaultClass, ""
	}
	for _, exact := range c.GPUValues {
		if v == exact {
			return strings.ReplaceAll(c.ClassTemplate, "{spec}", "default"), "default"
		}
	}
	for _, prefix := range c.GPUPrefixes {
		if strings.HasPrefix(v, prefix) {
			spec := strings.Trim(strings.TrimPrefix(v, prefix), "-_. ")
			if spec == "" {
				spec = "default"
			}
			return strings.ReplaceAll(c.ClassTemplate, "{spec}", spec), spec
		}
	}
	// A value that is not a GPU marker names the class directly.
	return v, ""
}
