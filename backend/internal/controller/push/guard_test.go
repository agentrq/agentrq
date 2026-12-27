// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package push

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
)

// newSendingController is a controller as New makes it, client included,
// whose user 7 has a subscription at each of endpoints on workspace 3.
func newSendingController(t *testing.T, endpoints ...string) (*controller, *mock_repo.MockRepository) {
	t.Helper()
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	c := New(Params{Config: Config{VAPIDPublicKey: pub, VAPIDPrivateKey: priv}, Repository: repo}).(*controller)
	var subs []model.PushSubscription
	for i, e := range endpoints {
		p256dh, auth := newTestSubscriptionKeys(t)
		subs = append(subs, model.PushSubscription{ID: int64(i + 1), Endpoint: e, P256dh: p256dh, Auth: auth})
	}
	repo.EXPECT().ListPushSubscriptionsByUserAndWorkspace(gomock.Any(), int64(7), int64(3)).Return(subs, nil).AnyTimes()
	return c, repo
}

func send(c *controller) {
	c.sendToUser(context.Background(), 7, 3, 0, PushTypeTaskCreate, pushPayload{Title: "hi"})
}

// outside answers for push services by host, and passes any other address on
// to the client's own transport.
type outside struct {
	hosts map[string]func(*http.Request) (*http.Response, error)
	next  http.RoundTripper
}

func (o outside) RoundTrip(r *http.Request) (*http.Response, error) {
	if answer, ok := o.hosts[r.URL.Host]; ok {
		return answer(r)
	}
	return o.next.RoundTrip(r)
}

func answerFrom(c *controller, hosts map[string]func(*http.Request) (*http.Response, error)) {
	client := c.vapid.next.(*http.Client)
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client.Transport = outside{hosts: hosts, next: next}
}

func created(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody, Request: r}, nil
}

// internalServer counts what reaches a server on this machine.
func internalServer(t *testing.T) (*httptest.Server, string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return srv, "http://localhost:" + port, &hits
}

func TestNoPushReachesAnInternalAddress(t *testing.T) {
	srv, byName, hits := internalServer(t)
	logs := captureLogs(t)
	c, _ := newSendingController(t, srv.URL+"/secret-path", byName+"/secret-path")
	send(c)
	if hits.Load() != 0 {
		t.Errorf("%d pushes reached the server's own machine", hits.Load())
	}
	var got string
	for len(logs) > 0 {
		got += <-logs
	}
	if !strings.Contains(got, "failed to send notification") || strings.Contains(got, "secret-path") {
		t.Errorf("the log should name the failure and not the subscription's address: %s", got)
	}
}

func TestNoPushFollowsARedirect(t *testing.T) {
	srv, _, hits := internalServer(t)
	c, _ := newSendingController(t, "https://push.example.com/a")
	answerFrom(c, map[string]func(*http.Request) (*http.Response, error){
		"push.example.com": func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {srv.URL}}, Body: http.NoBody, Request: r}, nil
		},
	})
	send(c)
	if hits.Load() != 0 {
		t.Errorf("the redirect was followed %d times", hits.Load())
	}
}

// A push service that does not answer holds up no other device, and is given
// up on.
func TestASlowPushServiceHoldsUpNoOtherDevice(t *testing.T) {
	defer func(was time.Duration) { sendTimeout = was }(sendTimeout)
	sendTimeout = time.Second
	c, _ := newSendingController(t, "https://slow.example.com/a", "https://ok.example.com/a")
	var gaveUp atomic.Bool
	delivered := make(chan bool, 1)
	answerFrom(c, map[string]func(*http.Request) (*http.Response, error){
		"slow.example.com": func(r *http.Request) (*http.Response, error) {
			select {
			case <-r.Context().Done():
				gaveUp.Store(true)
				return nil, r.Context().Err()
			case <-time.After(5 * time.Second):
				return created(r)
			}
		},
		"ok.example.com": func(r *http.Request) (*http.Response, error) {
			delivered <- gaveUp.Load()
			return created(r)
		},
	})
	start := time.Now()
	send(c)
	if <-delivered {
		t.Error("the working device waited for the slow one")
	}
	if !gaveUp.Load() || time.Since(start) > 4*time.Second {
		t.Errorf("the slow one was waited for %v", time.Since(start))
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) { return len(p), nil }

func TestAnEndlessAnswerIsNotReadThrough(t *testing.T) {
	c, _ := newSendingController(t, "https://push.example.com/a")
	answerFrom(c, map[string]func(*http.Request) (*http.Response, error){
		"push.example.com": func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(endless{}), Request: r}, nil
		},
	})
	done := make(chan struct{})
	go func() { send(c); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still reading the answer")
	}
}

func TestSaveSubscriptionTakesOnlyAPushServicesAddress(t *testing.T) {
	for _, endpoint := range []string{
		"http://fcm.googleapis.com/fcm/send/a",
		"ftp://push.example.com/a",
		"https://",
		"https://user:pass@push.example.com/a",
		"https://localhost/a",
		"https://api.localhost/a",
		"https://intranet/a",
		"https://intranet./a",
		"https://127.0.0.1/a",
		"https://[::1]/a",
		"https://10.1.2.3/a",
		"https://192.168.0.5:8080/a",
		"https://169.254.169.254/a",
		"https://0.0.0.0/a",
		"https://2130706433/a",
		"https://127.1/a",
		"not an address",
		"https://%zz/a",
	} {
		c, _, _ := newTestController(t, Config{})
		err := c.SaveSubscription(context.Background(), entity.SavePushSubscriptionRequest{Endpoint: endpoint})
		if !errors.Is(err, entity.ErrPushEndpoint) {
			t.Errorf("%q: err = %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{
		"https://fcm.googleapis.com/fcm/send/a",
		"https://updates.push.services.mozilla.com/wpush/v2/a",
		"https://web.push.apple.com/a",
		"https://wns2-bl2p.notify.windows.com/w/?token=a",
		"https://93.184.216.34/a",
	} {
		c, repo, ids := newTestController(t, Config{})
		ids.EXPECT().NextID().Return(int64(1))
		repo.EXPECT().SavePushSubscription(gomock.Any(), gomock.Any()).Return(nil)
		if err := c.SaveSubscription(context.Background(), entity.SavePushSubscriptionRequest{Endpoint: endpoint}); err != nil {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
}
