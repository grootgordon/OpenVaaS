package storage

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FSStore is a local filesystem backed object store. Each bucket is a
// directory under Root and each object is a file. Writes are atomic
// (temporary file + rename). It is meant for development and small
// deployments; production should use the S3 backend.
type FSStore struct {
	name string
	root string
	// per-key locks serialize concurrent writes to the same object.
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewFSStore(name, root string) (*FSStore, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &FSStore{name: name, root: abs, locks: map[string]*sync.Mutex{}}, nil
}

func (s *FSStore) Name() string { return s.name }
func (s *FSStore) Kind() string { return "fs" }

func (s *FSStore) keyLock(bucket, key string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := bucket + "/" + key
	l, ok := s.locks[k]
	if !ok {
		l = &sync.Mutex{}
		s.locks[k] = l
	}
	return l
}

func (s *FSStore) bucketDir(bucket string) (string, error) {
	if err := ValidateBucket(bucket); err != nil {
		return "", err
	}
	return filepath.Join(s.root, bucket), nil
}

// metadataDir holds one small JSON file per object whose content type
// differs from the one implied by the key extension.
const metadataDir = ".meta"

type objectMeta struct {
	ContentType string `json:"content_type"`
}

func (s *FSStore) metaPath(bucket, key string) (string, error) {
	dir, err := s.bucketDir(bucket)
	if err != nil {
		return "", err
	}
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	p := filepath.Join(dir, metadataDir, filepath.FromSlash(key))
	if !strings.HasPrefix(p, filepath.Join(dir, metadataDir)+string(os.PathSeparator)) {
		return "", fmt.Errorf("storage: key %q escapes bucket", key)
	}
	return p, nil
}

// contentType returns the stored content type, falling back to the key.
func (s *FSStore) contentType(bucket, key string) string {
	if p, err := s.metaPath(bucket, key); err == nil {
		if raw, err := os.ReadFile(p); err == nil {
			var m objectMeta
			if json.Unmarshal(raw, &m) == nil && m.ContentType != "" {
				return m.ContentType
			}
		}
	}
	return ContentTypeFor(key)
}

// writeMeta stores or removes the sidecar for an object.
func (s *FSStore) writeMeta(bucket, key, contentType string) {
	p, err := s.metaPath(bucket, key)
	if err != nil {
		return
	}
	if contentType == "" || contentType == ContentTypeFor(key) {
		os.Remove(p)
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	raw, err := json.Marshal(objectMeta{ContentType: contentType})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".meta-*")
	if err != nil {
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return
	}
	tmp.Close()
	if os.Rename(tmp.Name(), p) != nil {
		os.Remove(tmp.Name())
	}
}

func (s *FSStore) objectPath(bucket, key string) (string, error) {
	dir, err := s.bucketDir(bucket)
	if err != nil {
		return "", err
	}
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	p := filepath.Join(dir, filepath.FromSlash(key))
	if !strings.HasPrefix(p, dir+string(os.PathSeparator)) {
		return "", fmt.Errorf("storage: key %q escapes bucket", key)
	}
	return p, nil
}

func (s *FSStore) EnsureBucket(_ context.Context, bucket string) error {
	dir, err := s.bucketDir(bucket)
	if err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o755)
}

func (s *FSStore) BucketExists(_ context.Context, bucket string) (bool, error) {
	dir, err := s.bucketDir(bucket)
	if err != nil {
		return false, err
	}
	st, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return st.IsDir(), nil
}

func (s *FSStore) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts PutOptions) (ObjectInfo, error) {
	p, err := s.objectPath(bucket, key)
	if err != nil {
		return ObjectInfo{}, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return ObjectInfo{}, err
	}
	l := s.keyLock(bucket, key)
	l.Lock()
	defer l.Unlock()

	tmp, err := os.CreateTemp(filepath.Dir(p), ".put-*")
	if err != nil {
		return ObjectInfo{}, err
	}
	tmpName := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(tmpName)
	}()
	var written int64
	buf := make([]byte, 256<<10)
	for {
		select {
		case <-ctx.Done():
			return ObjectInfo{}, ctx.Err()
		default:
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				return ObjectInfo{}, werr
			}
			written += int64(n)
			if size >= 0 && written > size {
				return ObjectInfo{}, fmt.Errorf("storage: body larger than declared size %d", size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return ObjectInfo{}, rerr
		}
	}
	if size >= 0 && written != size {
		return ObjectInfo{}, fmt.Errorf("storage: body size %d does not match declared size %d", written, size)
	}
	if err := tmp.Sync(); err != nil {
		return ObjectInfo{}, err
	}
	if err := tmp.Close(); err != nil {
		return ObjectInfo{}, err
	}
	if err := os.Rename(tmpName, p); err != nil {
		return ObjectInfo{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return ObjectInfo{}, err
	}
	s.writeMeta(bucket, key, opts.ContentType)
	ct := opts.ContentType
	if ct == "" {
		ct = ContentTypeFor(key)
	}
	return ObjectInfo{Key: key, Size: st.Size(), ETag: fsETag(st), LastModified: st.ModTime(), ContentType: ct}, nil
}

func fsETag(st os.FileInfo) string {
	h := md5.Sum([]byte(strconv.FormatInt(st.Size(), 10) + ":" + strconv.FormatInt(st.ModTime().UnixNano(), 10)))
	return hex.EncodeToString(h[:])
}

type sectionReadCloser struct {
	*io.SectionReader
	closer io.Closer
}

func (s sectionReadCloser) Close() error { return s.closer.Close() }

func (s *FSStore) Get(ctx context.Context, bucket, key string, opts GetOptions) (io.ReadCloser, ObjectInfo, error) {
	p, err := s.objectPath(bucket, key)
	if err != nil {
		return nil, ObjectInfo{}, err
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ObjectInfo{}, ErrNotFound
		}
		return nil, ObjectInfo{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, ObjectInfo{}, err
	}
	info := ObjectInfo{Key: key, Size: st.Size(), ETag: fsETag(st), LastModified: st.ModTime(), ContentType: s.contentType(bucket, key)}
	if opts.IfNoneMatch != "" && etagMatches(opts.IfNoneMatch, info.ETag) {
		f.Close()
		return nil, info, ErrNotModified
	}
	if opts.Range == nil {
		return f, info, nil
	}
	start, end, err := resolveRange(*opts.Range, info.Size)
	if err != nil {
		f.Close()
		return nil, info, err
	}
	return sectionReadCloser{SectionReader: io.NewSectionReader(f, start, end-start+1), closer: f}, info, nil
}

func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "W/")
		if part == "*" || strings.Trim(part, `"`) == strings.Trim(etag, `"`) {
			return true
		}
	}
	return false
}

// resolveRange validates an inclusive range against an object size.
func resolveRange(r ByteRange, size int64) (int64, int64, error) {
	if size == 0 {
		return 0, 0, ErrInvalidRange
	}
	start, end := r.Start, r.End
	if start < 0 { // suffix range: last N bytes
		if end >= 0 {
			return 0, 0, ErrInvalidRange
		}
		n := -start
		if n > size {
			n = size
		}
		return size - n, size - 1, nil
	}
	if start >= size {
		return 0, 0, ErrInvalidRange
	}
	if end < 0 || end >= size {
		end = size - 1
	}
	if end < start {
		return 0, 0, ErrInvalidRange
	}
	return start, end, nil
}

func (s *FSStore) Head(_ context.Context, bucket, key string) (ObjectInfo, error) {
	p, err := s.objectPath(bucket, key)
	if err != nil {
		return ObjectInfo{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObjectInfo{}, ErrNotFound
		}
		return ObjectInfo{}, err
	}
	if st.IsDir() {
		return ObjectInfo{}, ErrNotFound
	}
	return ObjectInfo{Key: key, Size: st.Size(), ETag: fsETag(st), LastModified: st.ModTime(), ContentType: s.contentType(bucket, key)}, nil
}

func (s *FSStore) Delete(_ context.Context, bucket, key string) error {
	p, err := s.objectPath(bucket, key)
	if err != nil {
		return err
	}
	l := s.keyLock(bucket, key)
	l.Lock()
	defer l.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if mp, err := s.metaPath(bucket, key); err == nil {
		os.Remove(mp)
	}
	return nil
}

func (s *FSStore) List(ctx context.Context, bucket, prefix string, limit int) ([]ObjectInfo, error) {
	dir, err := s.bucketDir(bucket)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	prefix = strings.TrimPrefix(prefix, "/")
	var out []ObjectInfo
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".put-") || strings.HasPrefix(name, ".meta-") {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, ObjectInfo{Key: key, Size: info.Size(), ETag: fsETag(info), LastModified: info.ModTime(), ContentType: s.contentType(bucket, key)})
		if limit > 0 && len(out) >= limit {
			return io.EOF
		}
		return nil
	})
	if err != nil && err != io.EOF {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *FSStore) Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) error {
	src, info, err := s.Get(ctx, srcBucket, srcKey, GetOptions{})
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = s.Put(ctx, dstBucket, dstKey, src, info.Size, PutOptions{ContentType: info.ContentType})
	return err
}

func (s *FSStore) PresignGet(context.Context, string, string, time.Duration) (string, error) {
	return "", ErrNotSupported
}

func (s *FSStore) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", ErrNotSupported
}
