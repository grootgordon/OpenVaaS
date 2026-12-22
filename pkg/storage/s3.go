package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Config configures an S3 compatible store (MinIO, Ceph RGW, AWS S3,
// Alibaba Cloud OSS with S3 compatibility, ...).
type S3Config struct {
	Endpoint     string `yaml:"endpoint"`
	Region       string `yaml:"region"`
	AccessKey    string `yaml:"access_key"`
	SecretKey    string `yaml:"secret_key"`
	SessionToken string `yaml:"session_token"`
	UseSSL       bool   `yaml:"use_ssl"`
	// PathStyle forces path style addressing (bucket in the path).
	PathStyle *bool `yaml:"path_style"`
}

// S3Store implements Store on top of an S3 compatible service.
type S3Store struct {
	name   string
	client *minio.Client
}

func NewS3Store(name string, cfg S3Config) (*S3Store, error) {
	if cfg.Endpoint == "" {
		return nil, errors.New("storage: s3 endpoint is required")
	}
	opts := &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, cfg.SessionToken),
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	}
	if cfg.PathStyle != nil {
		if *cfg.PathStyle {
			opts.BucketLookup = minio.BucketLookupPath
		} else {
			opts.BucketLookup = minio.BucketLookupDNS
		}
	}
	c, err := minio.New(cfg.Endpoint, opts)
	if err != nil {
		return nil, err
	}
	return &S3Store{name: name, client: c}, nil
}

func (s *S3Store) Name() string { return s.name }
func (s *S3Store) Kind() string { return "s3" }

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var resp minio.ErrorResponse
	if errors.As(err, &resp) {
		switch resp.Code {
		case "NoSuchKey", "NoSuchBucket", "ResourceNotFound", "NotFound":
			return ErrNotFound
		case "InvalidRange", "RequestedRangeNotSatisfiable":
			return ErrInvalidRange
		}
	}
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *S3Store) EnsureBucket(ctx context.Context, bucket string) error {
	if err := ValidateBucket(bucket); err != nil {
		return err
	}
	exists, err := s.client.BucketExists(ctx, bucket)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{})
}

func (s *S3Store) BucketExists(ctx context.Context, bucket string) (bool, error) {
	if err := ValidateBucket(bucket); err != nil {
		return false, err
	}
	return s.client.BucketExists(ctx, bucket)
}

func (s *S3Store) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts PutOptions) (ObjectInfo, error) {
	if err := ValidateKey(key); err != nil {
		return ObjectInfo{}, err
	}
	ct := opts.ContentType
	if ct == "" {
		ct = ContentTypeFor(key)
	}
	info, err := s.client.PutObject(ctx, bucket, key, r, size, minio.PutObjectOptions{ContentType: ct})
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Key: key, Size: info.Size, ETag: strings.Trim(info.ETag, `"`), LastModified: time.Now(), ContentType: ct}, nil
}

func (s *S3Store) Get(ctx context.Context, bucket, key string, opts GetOptions) (io.ReadCloser, ObjectInfo, error) {
	if err := ValidateKey(key); err != nil {
		return nil, ObjectInfo{}, err
	}
	st, err := s.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return nil, ObjectInfo{}, mapErr(err)
	}
	info := objectInfoFrom(st)
	if opts.IfNoneMatch != "" && etagMatches(opts.IfNoneMatch, info.ETag) {
		return nil, info, ErrNotModified
	}
	gopts := minio.GetObjectOptions{}
	if opts.Range != nil {
		start, end, err := resolveRange(*opts.Range, info.Size)
		if err != nil {
			return nil, info, err
		}
		gopts.SetRange(start, end)
	}
	obj, err := s.client.GetObject(ctx, bucket, key, gopts)
	if err != nil {
		return nil, info, mapErr(err)
	}
	return obj, info, nil
}

func objectInfoFrom(st minio.ObjectInfo) ObjectInfo {
	ct := st.ContentType
	if ct == "" {
		ct = ContentTypeFor(st.Key)
	}
	return ObjectInfo{Key: st.Key, Size: st.Size, ETag: strings.Trim(st.ETag, `"`), LastModified: st.LastModified, ContentType: ct}
}

func (s *S3Store) Head(ctx context.Context, bucket, key string) (ObjectInfo, error) {
	if err := ValidateKey(key); err != nil {
		return ObjectInfo{}, err
	}
	st, err := s.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return ObjectInfo{}, mapErr(err)
	}
	return objectInfoFrom(st), nil
}

func (s *S3Store) Delete(ctx context.Context, bucket, key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	return s.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
}

func (s *S3Store) List(ctx context.Context, bucket, prefix string, limit int) ([]ObjectInfo, error) {
	prefix = strings.TrimPrefix(prefix, "/")
	ch := s.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true, MaxKeys: 1000})
	var out []ObjectInfo
	for st := range ch {
		if st.Err != nil {
			return nil, mapErr(st.Err)
		}
		if st.Key == "" {
			continue
		}
		out = append(out, objectInfoFrom(st))
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *S3Store) Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) error {
	_, err := s.client.CopyObject(ctx,
		minio.CopyDestOptions{Bucket: dstBucket, Object: dstKey},
		minio.CopySrcOptions{Bucket: srcBucket, Object: srcKey})
	return err
}

func (s *S3Store) PresignGet(ctx context.Context, bucket, key string, ttl time.Duration) (string, error) {
	u, err := s.client.PresignedGetObject(ctx, bucket, key, ttl, url.Values{})
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

func (s *S3Store) PresignPut(ctx context.Context, bucket, key string, ttl time.Duration) (string, error) {
	u, err := s.client.PresignedPutObject(ctx, bucket, key, ttl)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// StoreConfig is the YAML form of a store definition.
type StoreConfig struct {
	Type     string `yaml:"type"` // fs | s3
	Root     string `yaml:"root"` // fs only
	S3Config `yaml:",inline"`
}

// BuildStore creates a store from configuration.
func BuildStore(name string, cfg StoreConfig) (Store, error) {
	switch strings.ToLower(cfg.Type) {
	case "fs", "file", "local":
		if cfg.Root == "" {
			return nil, fmt.Errorf("storage: store %q: root is required for fs stores", name)
		}
		return NewFSStore(name, cfg.Root)
	case "s3", "minio", "oss":
		return NewS3Store(name, cfg.S3Config)
	default:
		return nil, fmt.Errorf("storage: store %q: unknown type %q", name, cfg.Type)
	}
}

// BuildRegistry creates all configured stores.
func BuildRegistry(stores map[string]StoreConfig, def string) (*Registry, error) {
	built := map[string]Store{}
	for name, cfg := range stores {
		s, err := BuildStore(name, cfg)
		if err != nil {
			return nil, err
		}
		built[name] = s
	}
	return NewRegistry(built, def)
}
