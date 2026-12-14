// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"encoding/json"
	"strings"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"
)

// SlackParams wires the Slack calls another instance re-sends here.
type SlackParams struct {
	// Routes is the group New returned, behind the signature check.
	Routes fiber.Router
	// Ctrl is the Slack controller itself, never the cluster wrapper, so a
	// re-sent call runs here and is never re-sent again.
	Ctrl slackctrl.Controller
	// Observe, if set, is told of each call received.
	Observe func(path, where string)
	// Go runs a call that Slack was already answered for; nil is a goroutine.
	Go func(func())
}

// Slack serves the calls slackctrl.Home re-sends to the account's owner. The
// caller verified Slack's signature; this listener verifies the proxy's.
// Events and buttons are answered 202 at once and run in the background, as
// the public handlers do; a slash command answers with Slack's reply.
func Slack(p SlackParams) {
	s := &slackHome{ctrl: p.Ctrl, observe: p.Observe, run: p.Go}
	if s.observe == nil {
		s.observe = func(string, string) {}
	}
	if s.run == nil {
		s.run = func(f func()) { go f() }
	}
	p.Routes.Post(strings.TrimPrefix(slackctrl.HomeEvents, Prefix), s.Event)
	p.Routes.Post(strings.TrimPrefix(slackctrl.HomeCommands, Prefix), s.Command)
	p.Routes.Post(strings.TrimPrefix(slackctrl.HomeApprovals, Prefix), s.action(slackctrl.HomeApprovals, slackctrl.Controller.HandleTaskApproval))
	p.Routes.Post(strings.TrimPrefix(slackctrl.HomePermissions, Prefix), s.action(slackctrl.HomePermissions, slackctrl.Controller.HandleMCPPermission))
}

type slackHome struct {
	ctrl    slackctrl.Controller
	observe func(string, string)
	run     func(func())
}

// Event runs a Slack event, such as a reply in a task's thread.
func (s *slackHome) Event(c fiber.Ctx) error {
	var payload slackctrl.SlackEventPayload
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	s.observe(slackctrl.HomeEvents, slackctrl.HomeReceived)
	s.run(func() {
		if err := s.ctrl.HandleSlackEvent(context.Background(), payload); err != nil {
			zlog.Error().Err(err).Msg("[cluster/slack] HandleSlackEvent error")
		}
	})
	return c.SendStatus(fiber.StatusAccepted)
}

// Command runs a slash command and answers with its reply to Slack.
func (s *slackHome) Command(c fiber.Ctx) error {
	var cmd slackctrl.SlashCommand
	if err := json.Unmarshal(c.BodyRaw(), &cmd); err != nil {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	s.observe(slackctrl.HomeCommands, slackctrl.HomeReceived)
	answer := slackctrl.SlashAnswer{}
	var err error
	answer.Text, answer.Ephemeral, err = s.ctrl.HandleSlashCommand(c.Context(), cmd.ChannelID, cmd.Text)
	if err != nil {
		answer.Error = err.Error()
	}
	body, _ := json.Marshal(answer) // strings and a bool: never fails
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	return c.Send(body)
}

// action runs a button press with handle.
func (s *slackHome) action(path string, handle func(slackctrl.Controller, context.Context, slackctrl.SlackBlockAction) error) fiber.Handler {
	return func(c fiber.Ctx) error {
		var action slackctrl.SlackBlockAction
		if err := json.Unmarshal(c.BodyRaw(), &action); err != nil {
			return c.SendStatus(fiber.StatusBadRequest)
		}
		s.observe(path, slackctrl.HomeReceived)
		s.run(func() {
			if err := handle(s.ctrl, context.Background(), action); err != nil {
				zlog.Error().Err(err).Str("actionID", action.ActionID).Msg("[cluster/slack] button handler error")
			}
		})
		return c.SendStatus(fiber.StatusAccepted)
	}
}
