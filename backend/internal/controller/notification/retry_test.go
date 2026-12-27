// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	mock_memq "github.com/agentrq/agentrq/backend/internal/service/mocks/memq"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	mock_smtp "github.com/agentrq/agentrq/backend/internal/service/mocks/smtp"
	"github.com/golang/mock/gomock"
)

var (
	refusedForGood   = &textproto.Error{Code: 554, Msg: "Message rejected"}
	refusedForNow    = &textproto.Error{Code: 451, Msg: "try again later"}
	cannotBeReached  = &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	lostAfterSending = &net.OpError{Op: "read", Err: errors.New("connection reset")}
)

// Sent again only where the email surely did not go out and may later, or one
// is sent twice, or a refusal for good is repeated.
func TestRefusedForAWhile(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{refusedForNow, true},
		{fmt.Errorf("sending: %w", refusedForNow), true},
		{&textproto.Error{Code: 421}, true},
		{cannotBeReached, true},
		{refusedForGood, false},
		{&textproto.Error{Code: 535}, false},
		{lostAfterSending, false},
		{errors.New("smtp host is not configured"), false},
	} {
		if got := refusedForAWhile(tc.err); got != tc.want {
			t.Errorf("%v: %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestHandleEmailTask_SendsAgainAFewTimes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		tries int
	}{
		{"sent", nil, 1},
		{"refused for good", refusedForGood, 1},
		{"refused for a while", refusedForNow, 4},
		{"unreachable", cannotBeReached, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			sender := mock_smtp.NewMockService(ctrl)
			sender.EXPECT().Send(gomock.Any(), gomock.Any()).Times(tc.tries).Return(tc.err)
			queued := make(chan memq.Task, 8)
			mq := mock_memq.NewMockService(ctrl)
			mq.EXPECT().AddTask(gomock.Any(), gomock.Any()).Times(tc.tries - 1).DoAndReturn(func(_ context.Context, rq memq.AddTaskRequest) error {
				queued <- rq.Task
				return nil
			})
			c := &controller{smtp: sender, memq: mq, queueID: 3, retryDelays: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}}

			task := memq.Task{Val: emailTask{To: "owner@example.com"}}
			for try := 1; ; try++ {
				if err := c.handleEmailTask(context.Background(), task); !errors.Is(err, tc.err) {
					t.Fatalf("try %d: %v, want %v", try, err, tc.err)
				}
				if try == tc.tries {
					break
				}
				select {
				case task = <-queued:
				case <-time.After(5 * time.Second):
					t.Fatalf("try %d was not queued again", try)
				}
				if got := task.Val.(emailTask); got.Retries != try || got.To != "owner@example.com" {
					t.Fatalf("queued %+v after try %d", got, try)
				}
			}
		})
	}
}

// A queue that has closed, or is full, loses the retry and no more.
func TestSendLater_AQueueThatRefuses(t *testing.T) {
	for _, err := range []error{memq.ErrQueueClosed, memq.ErrQueueFull} {
		// The bubble ends the timer's goroutine, and what it logs, here: left
		// running it races a later test that captures the log.
		synctest.Test(t, func(t *testing.T) {
			mq := mock_memq.NewMockService(gomock.NewController(t))
			mq.EXPECT().AddTask(gomock.Any(), gomock.Any()).Return(err)
			(&controller{memq: mq}).sendLater(time.Millisecond, emailTask{})
			time.Sleep(time.Second)
			synctest.Wait()
		})
	}
}

func TestSendLater_HoldsOnlySoMany(t *testing.T) {
	c := &controller{}
	c.waiting.Store(maxWaiting)

	c.sendLater(time.Hour, emailTask{})

	if got := c.waiting.Load(); got != maxWaiting {
		t.Errorf("waiting = %d, want %d", got, maxWaiting)
	}
}

// An account deleted between the refusal and the retry has had its address
// erased, and is sent nothing more.
func TestHandleEmailTask_SendsNothingAgainToAnAccountGone(t *testing.T) {
	for name, tc := range map[string]struct {
		user model.User
		err  error
		sent bool
	}{
		"there":      {user: model.User{Email: "owner@example.com"}, sent: true},
		"deleted":    {user: model.User{Email: "0abc@deleted"}},
		"no row":     {err: base.ErrNotFound},
		"unreadable": {err: errors.New("down")},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := mock_repo.NewMockRepository(ctrl)
			repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(tc.user, tc.err)
			sender := mock_smtp.NewMockService(ctrl)
			if tc.sent {
				sender.EXPECT().Send(gomock.Any(), gomock.Any()).Return(nil)
			}
			c := &controller{repo: repo, smtp: sender}

			err := c.handleEmailTask(context.Background(), memq.Task{Val: emailTask{To: "owner@example.com", Account: 7, Retries: 1}})

			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
