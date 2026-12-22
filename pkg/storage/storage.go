// Package storage defines the object store abstraction used by every
// service (MPS inputs/outputs, VOD media, CDN origin) with a local
// filesystem backend and an S3 compatible backend.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

var (
	// ErrNotFound is returned when an object or bucket does not exist.
	ErrNotFound = errors.New("storage: not found")
	// ErrNotModified is returned for conditional GETs that hit the origin cache.
	ErrNotModified = errors.New("storage: not modified")
	// ErrNotSupported is returned by backends without a capability.
	ErrNotSupported = errors.New("storage: not supported")
	// ErrInvalidRange is returned for malformed range requests.
	ErrInvalidRange = errors.New("storage: invalid range")
)

// ByteRange is an inclusive byte range [Start, End].
type ByteRange struct {
	Start int64
	End   int64 // -1 means "to the end of the object"
}

// ObjectInfo describes a stored object.
type ObjectInfo struct {
	Key          string
	Size         int64
	ETag         string
	LastModified time.Time
	ContentType  string
}

// PutOptions controls uploads.
type PutOptions struct {
	ContentType string
}

// GetOptions controls downloads.
type GetOptions struct {
	Range       *ByteRange
	IfNoneMatch string // return ErrNotModified when the ETag matches
}

// Store is a bucket based object store.
type Store interface {
	// Name is the configured name of the store instance.
	Name() string
	// Kind is the backend type ("fs", "s3").
	Kind() string
	EnsureBucket(ctx context.Context, bucket string) error
	BucketExists(ctx context.Context, bucket string) (bool, error)
	// Put stores an object. size may be -1 when unknown.
	Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts PutOptions) (ObjectInfo, error)
	// Get opens an object for reading. The returned ObjectInfo describes the
	// object (Size is the full object size; for ranged reads use the reader length).
	Get(ctx context.Context, bucket, key string, opts GetOptions) (io.ReadCloser, ObjectInfo, error)
	Head(ctx context.Context, bucket, key string) (ObjectInfo, error)
	Delete(ctx context.Context, bucket, key string) error
	// List returns up to limit objects under prefix (limit <= 0 means no limit).
	List(ctx context.Context, bucket, prefix string, limit int) ([]ObjectInfo, error)
	Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) error
	// PresignGet returns a time limited download URL, or ErrNotSupported.
	PresignGet(ctx context.Context, bucket, key string, ttl time.Duration) (string, error)
	// PresignPut returns a time limited upload URL, or ErrNotSupported.
	PresignPut(ctx context.Context, bucket, key string, ttl time.Duration) (string, error)
}

// ValidateKey rejects keys that could escape a bucket.
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("storage: empty object key")
	}
	if strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return fmt.Errorf("storage: invalid object key %q", key)
	}
	segs := strings.Split(key, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("storage: invalid object key %q", key)
		}
	}
	// Reserved names used internally by the filesystem backend.
	if segs[0] == ".meta" || strings.HasPrefix(segs[0], ".put-") {
		return fmt.Errorf("storage: object key %q uses a reserved prefix", key)
	}
	return nil
}

// ValidateBucket rejects bucket names that are not DNS compatible.
func ValidateBucket(bucket string) error {
	if len(bucket) < 3 || len(bucket) > 63 {
		return fmt.Errorf("storage: bucket name %q must be 3-63 characters", bucket)
	}
	for _, c := range bucket {
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' && c != '.' {
			return fmt.Errorf("storage: bucket name %q may only contain lowercase letters, digits, '-' and '.'", bucket)
		}
	}
	if bucket[0] == '-' || bucket[0] == '.' || bucket[len(bucket)-1] == '-' || bucket[len(bucket)-1] == '.' {
		return fmt.Errorf("storage: bucket name %q must start and end with a letter or digit", bucket)
	}
	return nil
}

// JoinKey joins path segments into an object key.
func JoinKey(parts ...string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(p, "/")
		if p != "" {
			clean = append(clean, p)
		}
	}
	return path.Join(clean...)
}

// Registry resolves store instances by configured name.
type Registry struct {
	stores  map[string]Store
	def     string
	ordered []string
}

func NewRegistry(stores map[string]Store, def string) (*Registry, error) {
	r := &Registry{stores: map[string]Store{}, def: def}
	for name, s := range stores {
		r.stores[name] = s
		r.ordered = append(r.ordered, name)
	}
	if len(r.stores) == 0 {
		return nil, errors.New("storage: no stores configured")
	}
	if def == "" {
		for name := range r.stores {
			if def == "" || name < def {
				def = name
			}
		}
		r.def = def
	}
	if _, ok := r.stores[r.def]; !ok {
		return nil, fmt.Errorf("storage: default store %q is not configured", r.def)
	}
	return r, nil
}

// Get returns a store by name; an empty name returns the default store.
func (r *Registry) Get(name string) (Store, error) {
	if name == "" {
		name = r.def
	}
	s, ok := r.stores[name]
	if !ok {
		return nil, fmt.Errorf("storage: store %q is not configured", name)
	}
	return s, nil
}

// Default returns the default store.
func (r *Registry) Default() Store { return r.stores[r.def] }

// Names returns configured store names.
func (r *Registry) Names() []string { return append([]string(nil), r.ordered...) }

// ContentTypeFor guesses a content type from an object key.
func ContentTypeFor(key string) string {
	switch strings.ToLower(path.Ext(key)) {
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	case ".ts":
		return "video/mp2t"
	case ".m4s", ".mp4", ".m4v", ".m4a":
		return "video/mp4"
	case ".flv":
		return "video/x-flv"
	case ".mp3":
		return "audio/mpeg"
	case ".aac":
		return "audio/aac"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".srt":
		return "application/x-subrip; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".key":
		return "application/octet-stream"
	default:
		return "application/octet-stream"
	}
}
