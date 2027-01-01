// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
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
		// PublicURL is the object's address under publicUrl, or "" when
		// there is none: the bucket is then private, and the server sends
		// readers to a SignedURL.
		PublicURL(ctx context.Context, namespace, key string) string
		// Has reports whether the object is in the bucket.
		Has(ctx context.Context, namespace, key string) (bool, error)
		// SignedURL is a link that reads the object for ttl, or until the
		// credentials that sign it expire if sooner (at least 15 minutes),
		// served as contentType when that is set and as stored otherwise.
		// It is made for a reader about to follow it, and never stored.
		SignedURL(ctx context.Context, namespace, key, contentType string, ttl time.Duration) (string, error)
	}
	S3API interface {
		HeadObject(ctx context.Context, params *s3.HeadObjectInput, optFns ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
		PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
		GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
		DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	}
	Presigner interface {
		PresignGetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error)
	}
	service struct {
		client  S3API
		presign Presigner
		creds   aws.CredentialsProvider
		// renew is how much earlier than they expire creds says they do:
		// the SDK's cache moves Expires back by its ExpiryWindow.
		renew     time.Duration
		bucket    string
		publicURL string
	}
	// Config is one S3 bucket's settings: the s3 section, or another
	// section's own bucket, such as ssl.s3.
	Config struct {
		Enabled bool `yaml:"enabled"`
		// Endpoint is an S3-compatible store's, addressed path-style. Unset,
		// it is AWS's own for the region, addressed by bucket name.
		Endpoint string `yaml:"endpoint"`
		// AccessKey and SecretAccessKey are set together. Both unset, the
		// AWS SDK's default credentials are used: its environment variables,
		// or the IAM role of the task, pod or instance.
		AccessKey       string `yaml:"accessKey"`
		SecretAccessKey string `yaml:"secretAccessKey"`
		Region          string `yaml:"region"`
		Bucket          string `yaml:"bucket"`
		// PublicURL is the base public links are made from, such as a CDN.
		// Unset, the bucket can stay private: the server's links redirect to
		// signed ones.
		PublicURL string `yaml:"publicUrl"`
	}
)

const cfgKey = "s3"

type err string

func (e err) Error() string { return string(e) }

// ErrHalfCredentials is an access key without its secret, or a secret
// without its key: it would otherwise fall through to the default
// credentials, which are not the ones meant.
const ErrHalfCredentials err = "accessKey and secretAccessKey are set together, or both left empty for the AWS SDK's default credentials, such as an IAM role"

// renewWindow is how long before they expire the default credentials, such
// as an IAM role's, are replaced: the least a SignedURL reads for. It is
// well under the shortest they last (an hour, from STS), or every call
// would fetch new ones.
const renewWindow = 15 * time.Minute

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
	load := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(cfg.Region)}
	switch {
	case cfg.AccessKey != "" && cfg.SecretAccessKey != "":
		load = append(load, awsconfig.WithCredentialsProvider(newCredentialsProvider(cfg.AccessKey, cfg.SecretAccessKey)))
	case cfg.AccessKey != "" || cfg.SecretAccessKey != "":
		return nil, ErrHalfCredentials
	default:
		load = append(load, awsconfig.WithCredentialsCacheOptions(func(o *aws.CredentialsCacheOptions) {
			o.ExpiryWindow = renewWindow
		}))
	}
	renew := time.Duration(0)
	if cfg.AccessKey == "" {
		renew = renewWindow
	}
	acfg, err := loadAWSConfig(context.Background(), load...)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(cfg.Endpoint)
	client := s3.NewFromConfig(acfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = true
		}
		// The SDK's default flexible checksums are refused by some S3-compatible stores.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	return &service{
		client:    client,
		presign:   s3.NewPresignClient(client),
		creds:     acfg.Credentials,
		renew:     renew,
		bucket:    cfg.Bucket,
		publicURL: strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/"),
	}, nil
}

// PutPrivate stores the data in s3
func (s *service) PutPrivate(ctx context.Context, namespace, key string, data []byte, contentType string) (string, error) {
	actualKey := namespace + "/" + key
	zlog.Info().Str("bucket", s.bucket).Str("key", svclog.Scrub(actualKey)).Int("size", len(data)).Msg("S3 PutPrivate initiated")
	o, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(actualKey),
		Body:        bytes.NewReader(data),
		ContentType: &contentType,
	})
	if err != nil {
		zlog.Error().Err(err).Str("bucket", s.bucket).Str("key", svclog.Scrub(actualKey)).Msg("S3 PutPrivate failed")
		return "", err
	}
	etag := ""
	if o.ETag != nil {
		etag = *o.ETag
	}
	zlog.Info().Str("etag", etag).Msg("S3 PutPrivate succeeded")
	return etag, nil
}

// ErrAccessDenied is a read the bucket refused: of an object it holds, or,
// without s3:ListBucket, of one it does not.
const ErrAccessDenied err = "s3: access denied"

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
		// Without s3:ListBucket a missing key is answered this way. A wrong
		// clock or key is a 403 too, under a code of its own.
		if apiErr, ok := errors.AsType[smithy.APIError](err); ok && apiErr.ErrorCode() == "AccessDenied" {
			return nil, fmt.Errorf("%w: %w", ErrAccessDenied, err)
		}
		return nil, err
	}
	defer o.Body.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(o.Body); err != nil {
		// As the client's own failures are, or it reads as the database's.
		return nil, &url.Error{Op: "Get", URL: actualKey, Err: err}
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
		zlog.Error().Err(err).Str("bucket", s.bucket).Str("key", svclog.Scrub(actualKey)).Msg("S3 Delete failed")
	}
	return err
}

// PublicURL is the object's address under publicUrl, each path segment
// escaped, or "" when there is no publicUrl.
func (s *service) PublicURL(_ context.Context, namespace, key string) string {
	if s.publicURL == "" {
		return ""
	}
	segs := strings.Split(namespace+"/"+key, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return s.publicURL + "/" + strings.Join(segs, "/")
}

func (s *service) Has(ctx context.Context, namespace, key string) (bool, error) {
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(namespace + "/" + key)})
	var re *awshttp.ResponseError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound:
		return false, nil
	}
	return false, err
}

func (s *service) SignedURL(ctx context.Context, namespace, key, contentType string, ttl time.Duration) (string, error) {
	in := &s3.GetObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(namespace + "/" + key),
		// An object is never rewritten, only replaced under a new key.
		ResponseCacheControl: aws.String("private, max-age=3600, immutable"),
	}
	if contentType != "" {
		in.ResponseContentType = aws.String(contentType)
	}
	// Signed at the start of its slot, a link is the same for every reader
	// within one, so a browser reads the file from its cache.
	at := now()
	from := at.UTC().Truncate(SignWindow)
	// A link signed with credentials that expire sooner dies with them, so
	// it says so.
	if s.creds != nil {
		if c, err := s.creds.Retrieve(ctx); err == nil && c.CanExpire {
			if end := c.Expires.Add(s.renew); end.After(at) && end.Sub(from) < ttl {
				ttl = end.Sub(from)
			}
		}
	}
	req, err := s.presign.PresignGetObject(ctx, in, s3.WithPresignExpires(ttl), func(o *s3.PresignOptions) {
		o.Presigner = slotSigner{o.Presigner, from}
	})
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

// SignWindow is the slot a SignedURL is signed at the start of.
const SignWindow = 15 * time.Minute

var now = time.Now

// slotSigner signs as at the start of the slot, not the moment.
type slotSigner struct {
	s3.HTTPPresignerV4
	from time.Time
}

func (p slotSigner) PresignHTTP(ctx context.Context, c aws.Credentials, r *http.Request, payloadHash, service, region string, _ time.Time, optFns ...func(*v4.SignerOptions)) (string, http.Header, error) {
	return p.HTTPPresignerV4.PresignHTTP(ctx, c, r, payloadHash, service, region, p.from, optFns...)
}

func newCredentialsProvider(accessKey, secretKey string) aws.CredentialsProviderFunc {
	return func(ctx context.Context) (aws.Credentials, error) {
		return aws.Credentials{
			AccessKeyID:     accessKey,
			SecretAccessKey: secretKey,
		}, nil
	}
}
