package artifact

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3 uses a dedicated private bucket. The client must not follow redirects
// to a different storage endpoint or accept credentials from the caller.
type S3 struct {
	client *s3.Client
	bucket string
}

func OpenS3(ctx context.Context, bucket, region, endpoint string) (*S3, error) {
	if bucket == "" || strings.ContainsAny(bucket, "/:") || region == "" {
		return nil, fmt.Errorf("S3 bucket and region are required: %w", ErrInvalid)
	}
	if endpoint != "" {
		u, err := url.Parse(endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(endpoint, "?#") {
			return nil, fmt.Errorf("S3 endpoint must be a plain https URL: %w", ErrInvalid)
		}
	}
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region), config.WithHTTPClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if err != nil {
		return nil, ErrStorage
	}
	return &S3{s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = true
		}
	}), bucket}, nil
}

func (s *S3) Put(ctx context.Context, key string, b []byte) error {
	if !digestPattern.MatchString(key) {
		return ErrInvalid
	}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key, Body: bytes.NewReader(b), IfNoneMatch: aws.String("*")})
	if err != nil {
		return ErrStorage
	}
	return nil
}
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if !digestPattern.MatchString(key) {
		return nil, ErrInvalid
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return nil, ErrStorage
	}
	return out.Body, nil
}
func (s *S3) Delete(ctx context.Context, key string) error {
	if !digestPattern.MatchString(key) {
		return ErrInvalid
	}
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return ErrStorage
	}
	return nil
}
