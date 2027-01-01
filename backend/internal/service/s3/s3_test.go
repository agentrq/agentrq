// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package s3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	configmocks "github.com/agentrq/agentrq/backend/internal/service/mocks/config"
	mocks "github.com/agentrq/agentrq/backend/internal/service/mocks/s3"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("reading the upload body failed")
}

func TestS3(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockS3 := mocks.NewMockS3API(ctrl)
	mockConfig := configmocks.NewMockService(ctrl)
	s := &service{client: mockS3, bucket: "test-bucket"}

	t.Run("PutPrivate", func(t *testing.T) {
		mockS3.EXPECT().PutObject(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, in *awss3.PutObjectInput, _ ...func(*awss3.Options)) (*awss3.PutObjectOutput, error) {
			assert.Equal(t, "ns/key", *in.Key)
			// A private object carries no ACL, so the bucket's own policy applies.
			assert.Empty(t, in.ACL)
			return &awss3.PutObjectOutput{ETag: aws.String("etag-456")}, nil
		})
		etag, err := s.PutPrivate(context.Background(), "ns", "key", []byte("data"), "text/plain")
		assert.NoError(t, err)
		assert.Equal(t, "etag-456", etag)

		// nil ETag case
		mockS3.EXPECT().PutObject(gomock.Any(), gomock.Any()).Return(&awss3.PutObjectOutput{
			ETag: nil,
		}, nil)
		etag, err = s.PutPrivate(context.Background(), "ns", "key", []byte("data"), "text/plain")
		assert.NoError(t, err)
		assert.Equal(t, "", etag)

		mockS3.EXPECT().PutObject(gomock.Any(), gomock.Any()).Return(nil, errors.New("S3 unavailable"))
		_, err = s.PutPrivate(context.Background(), "ns", "key", []byte("data"), "text/plain")
		assert.Error(t, err)
	})

	t.Run("Get", func(t *testing.T) {
		mockS3.EXPECT().GetObject(gomock.Any(), gomock.Any()).Return(&awss3.GetObjectOutput{
			Body: io.NopCloser(bytes.NewReader([]byte("test-data"))),
		}, nil)
		data, err := s.Get(context.Background(), "ns", "key")
		assert.NoError(t, err)
		assert.Equal(t, []byte("test-data"), data)

		// Only a key with no object is fs.ErrNotExist; another error is not.
		mockS3.EXPECT().GetObject(gomock.Any(), gomock.Any()).Return(nil, errors.New("S3 unavailable"))
		_, err = s.Get(context.Background(), "ns", "key")
		assert.Error(t, err)
		assert.NotErrorIs(t, err, fs.ErrNotExist)
		mockS3.EXPECT().GetObject(gomock.Any(), gomock.Any()).Return(nil, &types.NoSuchKey{})
		_, err = s.Get(context.Background(), "ns", "key")
		assert.ErrorIs(t, err, fs.ErrNotExist)
		assert.ErrorAs(t, err, new(*types.NoSuchKey))

		// Without s3:ListBucket a missing key is denied rather than absent. No
		// other refusal is: a wrong clock is a 403 too.
		for code, denied := range map[string]bool{"AccessDenied": true, "RequestTimeTooSkewed": false} {
			mockS3.EXPECT().GetObject(gomock.Any(), gomock.Any()).Return(nil, &smithy.GenericAPIError{Code: code})
			_, err = s.Get(context.Background(), "ns", "key")
			assert.Error(t, err)
			assert.Equal(t, denied, errors.Is(err, ErrAccessDenied), code)
		}
		assert.Equal(t, "s3: access denied", ErrAccessDenied.Error())

		// A body that fails part way is an error, not a short file.
		mockS3.EXPECT().GetObject(gomock.Any(), gomock.Any()).Return(&awss3.GetObjectOutput{
			Body: io.NopCloser(failingReader{}),
		}, nil)
		_, err = s.Get(context.Background(), "ns", "key")
		assert.Error(t, err)
	})

	t.Run("Delete", func(t *testing.T) {
		mockS3.EXPECT().DeleteObject(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, in *awss3.DeleteObjectInput, _ ...func(*awss3.Options)) (*awss3.DeleteObjectOutput, error) {
			assert.Equal(t, "test-bucket", *in.Bucket)
			assert.Equal(t, "ns/key", *in.Key)
			return &awss3.DeleteObjectOutput{}, nil
		})
		assert.NoError(t, s.Delete(context.Background(), "ns", "key"))

		mockS3.EXPECT().DeleteObject(gomock.Any(), gomock.Any()).Return(nil, errors.New("S3 unavailable"))
		assert.Error(t, s.Delete(context.Background(), "ns", "key"))
	})

	t.Run("New", func(t *testing.T) {
		mockConfig.EXPECT().Populate("s3", gomock.Any()).Return(nil)
		svc, err := New(Params{Config: mockConfig})
		assert.NoError(t, err)
		assert.NotNil(t, svc)

		mockConfig.EXPECT().Populate("s3", gomock.Any()).Return(errors.New("no s3 section in the config"))
		_, err = New(Params{Config: mockConfig})
		assert.Error(t, err)

		// AWS Config error
		mockConfig.EXPECT().Populate("s3", gomock.Any()).Return(nil)
		oldLoader := loadAWSConfig
		loadAWSConfig = func(ctx context.Context, optFns ...func(*awsconfig.LoadOptions) error) (aws.Config, error) {
			return aws.Config{}, errors.New("aws config error")
		}
		defer func() { loadAWSConfig = oldLoader }()

		_, err = New(Params{Config: mockConfig})
		assert.Error(t, err)
	})

	t.Run("PublicURL", func(t *testing.T) {
		// No publicUrl: the bucket is private, and the server links its objects.
		mockConfig.EXPECT().Populate("s3", gomock.Any()).DoAndReturn(func(_ string, v any) error {
			*v.(*Config) = Config{Endpoint: "https://s3.example.com/", Bucket: "my bucket"}
			return nil
		})
		svc, err := New(Params{Config: mockConfig})
		assert.NoError(t, err)
		assert.Empty(t, svc.PublicURL(context.Background(), "attachments", "a?b"))

		mockConfig.EXPECT().Populate("s3", gomock.Any()).DoAndReturn(func(_ string, v any) error {
			*v.(*Config) = Config{Endpoint: "https://s3.example.com", Bucket: "b", PublicURL: " https://cdn.example.com/files/ "}
			return nil
		})
		svc, err = New(Params{Config: mockConfig})
		assert.NoError(t, err)
		assert.Equal(t, "https://cdn.example.com/files/attachments/x/y%3Fz", svc.PublicURL(context.Background(), "attachments", "x/y?z"))
	})

	t.Run("Has", func(t *testing.T) {
		mockS3.EXPECT().HeadObject(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, in *awss3.HeadObjectInput, _ ...func(*awss3.Options)) (*awss3.HeadObjectOutput, error) {
			assert.Equal(t, "test-bucket", *in.Bucket)
			assert.Equal(t, "ns/key", *in.Key)
			return &awss3.HeadObjectOutput{}, nil
		})
		ok, err := s.Has(context.Background(), "ns", "key")
		assert.NoError(t, err)
		assert.True(t, ok)

		status := func(code int) error {
			return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{
				Response: &smithyhttp.Response{Response: &http.Response{StatusCode: code}}, Err: errors.New("head"),
			}}
		}
		mockS3.EXPECT().HeadObject(gomock.Any(), gomock.Any()).Return(nil, status(http.StatusNotFound))
		ok, err = s.Has(context.Background(), "ns", "key")
		assert.NoError(t, err)
		assert.False(t, ok)

		// Forbidden is not "missing": without s3:ListBucket, S3 says 403 for both.
		mockS3.EXPECT().HeadObject(gomock.Any(), gomock.Any()).Return(nil, status(http.StatusForbidden))
		_, err = s.Has(context.Background(), "ns", "key")
		assert.Error(t, err)
	})

	t.Run("SignedURL", func(t *testing.T) {
		// Five minutes into a slot: every link is signed as at its start.
		slot := time.Date(2026, 1, 2, 10, 15, 0, 0, time.UTC)
		oldNow := now
		defer func() { now = oldNow }()
		now = func() time.Time { return slot.Add(5 * time.Minute) }

		svc, err := NewFromConfig(Config{Endpoint: "https://s3.example.com", Bucket: "b", Region: "us-east-1", AccessKey: "ak", SecretAccessKey: "sk"})
		assert.NoError(t, err)
		link, err := svc.SignedURL(context.Background(), "skills", "x/y", "text/plain; charset=utf-8", time.Hour)
		assert.NoError(t, err)
		assert.True(t, strings.HasPrefix(link, "https://s3.example.com/b/skills/x/y?"), link)
		assert.Contains(t, link, "X-Amz-Expires=3600")
		assert.Contains(t, link, "X-Amz-Signature=")
		assert.Contains(t, link, "response-content-type=text%2Fplain%3B%20charset%3Dutf-8")
		assert.Contains(t, link, "X-Amz-Date=20260102T101500Z")
		assert.Contains(t, link, "response-cache-control=private%2C%20max-age%3D3600%2C%20immutable")
		// The same link for anyone later in the slot, so a browser has it cached.
		now = func() time.Time { return slot.Add(14 * time.Minute) }
		again, err := svc.SignedURL(context.Background(), "skills", "x/y", "text/plain; charset=utf-8", time.Hour)
		assert.NoError(t, err)
		assert.Equal(t, link, again)
		now = func() time.Time { return slot.Add(5 * time.Minute) }

		// No type asked for: the object is served as stored.
		link, err = svc.SignedURL(context.Background(), "avatars", "u-1/a.png", "", time.Minute)
		assert.NoError(t, err)
		assert.NotContains(t, link, "response-content-type")
		assert.Contains(t, link, "X-Amz-Expires=60")

		// Credentials that expire sooner cut the link short to match; others,
		// and ones that cannot be read, leave it be.
		expiresIn := func(left time.Duration, canExpire bool, err error) aws.CredentialsProviderFunc {
			return func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: "ak", SecretAccessKey: "sk", CanExpire: canExpire, Expires: now().Add(left)}, err
			}
		}
		for _, tc := range []struct {
			creds aws.CredentialsProviderFunc
			short bool
		}{
			{expiresIn(20*time.Minute, true, nil), true},
			{expiresIn(2*time.Hour, true, nil), false},
			{expiresIn(-time.Minute, true, nil), false},
			{expiresIn(20*time.Minute, false, nil), false},
			{expiresIn(20*time.Minute, true, errors.New("no role")), false},
		} {
			presign := mocks.NewMockPresigner(ctrl)
			presign.EXPECT().PresignGetObject(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ *awss3.GetObjectInput, optFns ...func(*awss3.PresignOptions)) (*v4.PresignedHTTPRequest, error) {
				var o awss3.PresignOptions
				for _, fn := range optFns {
					fn(&o)
				}
				// From the slot's start: 5 minutes past it, and 20 left.
				if short := o.Expires == 25*time.Minute; short != tc.short || (!short && o.Expires != time.Hour) {
					t.Errorf("signed for %s, want short %v", o.Expires, tc.short)
				}
				return &v4.PresignedHTTPRequest{URL: "https://signed"}, nil
			})
			_, err = (&service{bucket: "b", presign: presign, creds: tc.creds}).SignedURL(context.Background(), "artifacts", "x/y", "", time.Hour)
			assert.NoError(t, err)
		}

		// The SDK's cache says credentials expire renewWindow before they do:
		// one it is about to renew still signs for that long, not for nothing.
		presign := mocks.NewMockPresigner(ctrl)
		presign.EXPECT().PresignGetObject(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ *awss3.GetObjectInput, optFns ...func(*awss3.PresignOptions)) (*v4.PresignedHTTPRequest, error) {
			var o awss3.PresignOptions
			for _, fn := range optFns {
				fn(&o)
			}
			if want := 5*time.Minute + time.Second + renewWindow; o.Expires != want {
				t.Errorf("signed for %s, want %s", o.Expires, want)
			}
			return &v4.PresignedHTTPRequest{URL: "https://signed"}, nil
		})
		_, err = (&service{bucket: "b", presign: presign, creds: expiresIn(time.Second, true, nil), renew: renewWindow}).SignedURL(context.Background(), "artifacts", "x/y", "", time.Hour)
		assert.NoError(t, err)

		presign = mocks.NewMockPresigner(ctrl)
		presign.EXPECT().PresignGetObject(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("no credentials"))
		_, err = (&service{bucket: "b", presign: presign}).SignedURL(context.Background(), "artifacts", "x/y", "", time.Hour)
		assert.Error(t, err)
	})

	t.Run("Credentials", func(t *testing.T) {
		oldLoader := loadAWSConfig
		defer func() { loadAWSConfig = oldLoader }()
		var provided bool
		var window time.Duration
		loadAWSConfig = func(ctx context.Context, optFns ...func(*awsconfig.LoadOptions) error) (aws.Config, error) {
			var o awsconfig.LoadOptions
			for _, fn := range optFns {
				assert.NoError(t, fn(&o))
			}
			provided = o.Credentials != nil
			window = 0
			if o.CredentialsCacheOptions != nil {
				var c aws.CredentialsCacheOptions
				o.CredentialsCacheOptions(&c)
				window = c.ExpiryWindow
			}
			return aws.Config{}, nil
		}

		// Both keys: those, and nothing else.
		_, err := NewFromConfig(Config{AccessKey: "ak", SecretAccessKey: "sk", Bucket: "b"})
		assert.NoError(t, err)
		assert.True(t, provided, "the keys given are not the ones used")

		// Neither: the SDK's default credentials, such as an IAM role.
		_, err = NewFromConfig(Config{Bucket: "b"})
		assert.NoError(t, err)
		assert.False(t, provided, "an empty key and secret still replace the default credentials")
		// A role's credentials are replaced a while before they expire, but
		// not so long before that an hour's STS credentials always are.
		assert.Equal(t, renewWindow, window)
		assert.Less(t, renewWindow, 30*time.Minute)

		// Half a pair is refused rather than left to the default credentials.
		for _, cfg := range []Config{{AccessKey: "ak"}, {SecretAccessKey: "sk"}} {
			_, err = NewFromConfig(cfg)
			assert.ErrorIs(t, err, ErrHalfCredentials)
			assert.Contains(t, err.Error(), "accessKey and secretAccessKey are set together")
		}
	})

	t.Run("NewCredentialsProvider", func(t *testing.T) {
		fn := newCredentialsProvider("ak", "sk")
		creds, err := fn(context.Background())
		assert.NoError(t, err)
		assert.Equal(t, "ak", creds.AccessKeyID)
		assert.Equal(t, "sk", creds.SecretAccessKey)
	})
}

// Cut short, an object's body fails with what a cut database connection does.
func TestGet_ACutBodyIsNotTheDatabases(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := mocks.NewMockS3API(ctrl)
	client.EXPECT().GetObject(gomock.Any(), gomock.Any()).Return(&awss3.GetObjectOutput{Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))}, nil)
	_, err := (&service{client: client, bucket: "b"}).Get(t.Context(), "ns", "key")
	if !errors.Is(err, io.ErrUnexpectedEOF) || dberr.Is(err) {
		t.Errorf("got %v, the database's: %v", err, dberr.Is(err))
	}
}

// roundTripper answers every request with an empty 200, keeping the last.
type roundTripper struct{ last *http.Request }

func (r *roundTripper) Do(req *http.Request) (*http.Response, error) {
	r.last = req
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

// TestS3_AWS runs the real SDK with no endpoint and no keys, as on AWS with
// an IAM role: the request goes to AWS's endpoint for the region, by bucket
// name, signed with the default credentials (here the SDK's env vars).
func TestS3_AWS(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "role-ak")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "role-sk")
	t.Setenv("AWS_SESSION_TOKEN", "role-token")
	rt := &roundTripper{}
	oldLoader := loadAWSConfig
	defer func() { loadAWSConfig = oldLoader }()
	loadAWSConfig = func(ctx context.Context, optFns ...func(*awsconfig.LoadOptions) error) (aws.Config, error) {
		return awsconfig.LoadDefaultConfig(ctx, append(optFns, awsconfig.WithHTTPClient(rt))...)
	}
	svc, err := NewFromConfig(Config{Region: "us-west-2", Bucket: "files"})
	assert.NoError(t, err)
	_, err = svc.Get(context.Background(), "avatars", "u-1/a.png")
	assert.NoError(t, err)
	if assert.NotNil(t, rt.last) {
		assert.Equal(t, "files.s3.us-west-2.amazonaws.com", rt.last.URL.Host)
		assert.Equal(t, "/avatars/u-1/a.png", rt.last.URL.Path)
		assert.Contains(t, rt.last.Header.Get("Authorization"), "Credential=role-ak/")
		assert.Equal(t, "role-token", rt.last.Header.Get("X-Amz-Security-Token"))
	}

	// An endpoint of its own is addressed path-style, as before.
	svc, err = NewFromConfig(Config{Endpoint: "https://minio.example", Region: "us-east-1", Bucket: "files", AccessKey: "ak", SecretAccessKey: "sk"})
	assert.NoError(t, err)
	_, err = svc.Get(context.Background(), "avatars", "u-1/a.png")
	assert.NoError(t, err)
	assert.Equal(t, "minio.example", rt.last.URL.Host)
	assert.Equal(t, "/files/avatars/u-1/a.png", rt.last.URL.Path)
	assert.Contains(t, rt.last.Header.Get("Authorization"), "Credential=ak/")
}
