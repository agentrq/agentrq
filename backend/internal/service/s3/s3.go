// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	zlog "github.com/rs/zerolog/log"
)

type (
	Params struct {
		Config config.Service
	}
	Service interface {
		PutPrivate(ctx context.Context, namespace, key string, data []byte, contentType string) (string, error)
		Get(ctx context.Context, namespace, key string) ([]byte, error)
		Delete(ctx context.Context, namespace, key string) error
		// PublicURL is where anyone can read an object, if the bucket lets them.
		PublicURL(ctx context.Context, namespace, key string) string
		// SignedURL is a link that reads an object for ttl, or "" when
		// publicUrl is set: a base of its own is one that needs no signature.
		SignedURL(ctx context.Context, namespace, key string, ttl time.Duration) (string, error)
	}
	S3API interface {
		PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
		GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
		DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	}
	Presigner interface {
		PresignGetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error)
	}
	service struct {
		client    S3API
		bucket    string
		publicURL string
		// presign is set when publicUrl is not: the endpoint and bucket are
		// only a guess at a public link, since the bucket may well be private.
		presign Presigner
	}
	// Config is one S3 bucket's settings: the s3 section, or another
	// section's own bucket, such as ssl.s3.
	Config struct {
		Enabled         bool   `yaml:"enabled"`
		Endpoint        string `yaml:"endpoint"`
		AccessKey       string `yaml:"accessKey"`
		SecretAccessKey string `yaml:"secretAccessKey"`
		Region          string `yaml:"region"`
		Bucket          string `yaml:"bucket"`
		// PublicURL is the base public links are made from, such as a CDN.
		// Unset, it is the endpoint and bucket, path-style.
		PublicURL string `yaml:"publicUrl"`
	}
)

const cfgKey = "s3"

var loadAWSConfig = awsconfig.LoadDefaultConfig

// New init a new s3 service
func New(p Params) (Service, error) {
	var cfg Config
	err := p.Config.Populate(cfgKey, &cfg)
	if err != nil {
		return nil, err
	}
	return NewFromConfig(cfg)
}

// NewFromConfig builds a client for the bucket cfg names.
func NewFromConfig(cfg Config) (Service, error) {
	fn := newCredentialsProvider(cfg.AccessKey, cfg.SecretAccessKey)
	ctx := context.Background()
	acfg, err := loadAWSConfig(
		ctx,
		awsconfig.WithCredentialsProvider(fn),
		awsconfig.WithRegion(cfg.Region),
	)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(acfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(cfg.Endpoint)
		o.UsePathStyle = true
		// The SDK's default flexible checksums are refused by some S3-compatible stores.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	s := &service{
		client:    client,
		bucket:    cfg.Bucket,
		publicURL: publicBase(cfg),
	}
	if strings.TrimSpace(cfg.PublicURL) == "" {
		s.presign = s3.NewPresignClient(client)
	}
	return s, nil
}

// PutPrivate stores the data in s3
func (s *service) PutPrivate(ctx context.Context, namespace, key string, data []byte, contentType string) (string, error) {
	actualKey := namespace + "/" + key
	zlog.Info().Str("bucket", s.bucket).Str("key", actualKey).Int("size", len(data)).Msg("S3 PutPrivate initiated")
	o, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(actualKey),
		Body:        bytes.NewReader(data),
		ContentType: &contentType,
	})
	if err != nil {
		zlog.Error().Err(err).Str("bucket", s.bucket).Str("key", actualKey).Msg("S3 PutPrivate failed")
		return "", err
	}
	etag := ""
	if o.ETag != nil {
		etag = *o.ETag
	}
	zlog.Info().Str("etag", etag).Msg("S3 PutPrivate succeeded")
	return etag, nil
}

// Get retrieves the data from s3. A key with no object answers an error that
// is fs.ErrNotExist, as a missing file on disk does, so a caller tells a
// missing object from a failed read without knowing the store.
func (s *service) Get(ctx context.Context, namespace, key string) ([]byte, error) {
	actualKey := namespace + "/" + key
	o, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(actualKey),
	})
	if err != nil {
		if _, ok := errors.AsType[*types.NoSuchKey](err); ok {
			return nil, fmt.Errorf("%w: %w", fs.ErrNotExist, err)
		}
		return nil, err
	}
	defer o.Body.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(o.Body); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Delete removes the data from s3
func (s *service) Delete(ctx context.Context, namespace, key string) error {
	actualKey := namespace + "/" + key
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(actualKey),
	})
	if err != nil {
		zlog.Error().Err(err).Str("bucket", s.bucket).Str("key", actualKey).Msg("S3 Delete failed")
	}
	return err
}

// PublicURL is the object's address under the public base, each path
// segment escaped.
func (s *service) PublicURL(_ context.Context, namespace, key string) string {
	segs := strings.Split(namespace+"/"+key, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return s.publicURL + "/" + strings.Join(segs, "/")
}

func (s *service) SignedURL(ctx context.Context, namespace, key string, ttl time.Duration) (string, error) {
	if s.presign == nil {
		return "", nil
	}
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(namespace + "/" + key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

// publicBase is publicUrl, or the endpoint and bucket, path-style, without a
// trailing slash.
func publicBase(cfg Config) string {
	if base := strings.TrimSpace(cfg.PublicURL); base != "" {
		return strings.TrimRight(base, "/")
	}
	return strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/") + "/" + url.PathEscape(cfg.Bucket)
}

func newCredentialsProvider(accessKey, secretKey string) aws.CredentialsProviderFunc {
	return func(ctx context.Context) (aws.Credentials, error) {
		return aws.Credentials{
			AccessKeyID:     accessKey,
			SecretAccessKey: secretKey,
		}, nil
	}
}
