// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package slack provides HTTP handlers for Slack's Events API and
// Block Kit Interactive Components endpoints.
package slack

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	zlog "github.com/rs/zerolog/log"
)

const (
	errParseForm          err = "failed to parse form"
	errInvalidInteraction err = "invalid interaction payload"
)

// Params holds the dependencies for the Slack HTTP handler.
type Params struct {
	SlackCtrl slackctrl.Controller
	SlackSvc  slacksvc.Service
	TokenSvc  auth.TokenService
	BaseURL   string
	Mux       *http.ServeMux
	// Events, if set, claims each event before it runs, so a retry of one
	// already run is answered and not run again. Nil, every delivery runs.
	Events EventClaimer
	// Wrap, if set, wraps the handler of each signed path (events, commands,
	// interactions): cluster mode's Owner. Nil, the handlers are served as
	// they are.
	Wrap func(path string, h http.Handler) http.Handler
	// Handling counts the requests answered and still being handled, for
	// shutdown to wait on: Slack sends none of them again.
	Handling *sync.WaitGroup
}

// EventClaimer claims a Slack event's delivery: slackevents.Controller.
type EventClaimer interface {
	// Claim reports whether delivery is the first of its event, the one to
	// run it.
	Claim(ctx context.Context, delivery entity.SlackEventDelivery) (bool, error)
}

// The paths Slack signs its requests to.
const (
	PathEvents       = "/slack/events"
	PathCommands     = "/slack/commands"
	PathInteractions = "/slack/interactions"
)

// New registers the Slack webhook routes on the provided mux.
//
//	POST /slack/events       — Slack Events API (app_mention, app_uninstalled,
//	                            tokens_revoked, url_verification)
//	POST /slack/interactions — Slack Block Kit Interactive Components (button clicks)
//	GET  /slack/oauth/callback — Slack OAuth v2 callback redirect
//	POST /slack/commands     — Slack Slash Commands (e.g. /t)
func New(p Params) {
	wrap := p.Wrap
	if wrap == nil {
		wrap = func(_ string, h http.Handler) http.Handler { return h }
	}
	handling := p.Handling
	if handling == nil {
		handling = &sync.WaitGroup{}
	}
	p.Mux.Handle(PathEvents, wrap(PathEvents, eventsHandler(p.SlackSvc, p.SlackCtrl, p.Events, handling)))
	p.Mux.Handle(PathInteractions, wrap(PathInteractions, interactionsHandler(p.SlackSvc, p.SlackCtrl, handling)))
	p.Mux.Handle("/slack/oauth/callback", oauthCallbackHandler(p.TokenSvc, p.BaseURL))
	p.Mux.Handle(PathCommands, wrap(PathCommands, commandHandler(p.SlackSvc, p.SlackCtrl)))
}

// eventsHandler handles Slack Events API payloads.
func eventsHandler(svc slacksvc.Service, ctrl slackctrl.Controller, events EventClaimer, handling *sync.WaitGroup) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}

		if err := svc.VerifyRequest(r, body); err != nil {
			zlog.Warn().Err(err).Msg("[slack/events] signature verification failed")
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}

		var payload slackctrl.SlackEventPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}

		// Respond to Slack's url_verification challenge immediately
		if payload.Type == "url_verification" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": payload.Challenge})
			return
		}

		// Slack sends an event again when its answer is late, with the same
		// event id: only the first delivery runs it, and the others are
		// answered as if they had. A claim that fails is answered 503, for
		// Slack to send the event again.
		//
		// This is at most once, not exactly once: a process that stops after
		// the claim and before the run below loses the event, as Slack's retry
		// of it finds the claim and is not run. The run was already after the
		// answer, in a goroutine, so that window is not new.
		if events != nil {
			first, err := events.Claim(r.Context(), mapper.FromSlackEventRequestToEntity(r.Header, body))
			if err != nil {
				zlog.Error().Err(err).Msg("[slack/events] claiming the event failed")
				http.Error(w, "try again", http.StatusServiceUnavailable)
				return
			}
			if !first {
				w.WriteHeader(http.StatusOK)
				return
			}
		}

		// ACK immediately — Slack requires a response within 3 seconds
		w.WriteHeader(http.StatusOK)

		// Process in the background
		handling.Go(func() {
			defer recovery.Log("[slack/events] handling an event")
			if err := ctrl.HandleSlackEvent(context.Background(), payload); err != nil {
				zlog.Error().Err(err).Msg("[slack/events] HandleSlackEvent error")
			}
		})
	})
}

// interactionsHandler handles Slack Block Kit interactive component payloads.
// Slack sends a form-encoded `payload` field containing the JSON interaction data.
func interactionsHandler(svc slacksvc.Service, ctrl slackctrl.Controller, handling *sync.WaitGroup) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}

		if err := svc.VerifyRequest(r, body); err != nil {
			zlog.Warn().Err(err).Msg("[slack/interactions] signature verification failed")
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}

		interaction, err := readInteraction(r, body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if interaction.Type != "block_actions" {
			w.WriteHeader(http.StatusOK)
			return
		}

		// ACK immediately
		w.WriteHeader(http.StatusOK)

		for _, act := range interaction.Actions {
			if act.ActionID == slacksvc.OpenActionID {
				continue // a card's link to the task: Slack opened it
			}
			a := slackctrl.SlackBlockAction{
				ActionID:  act.ActionID,
				Value:     act.Value,
				BlockID:   act.BlockID,
				ChannelID: interaction.Channel.ID,
				MessageTS: interaction.Message.Ts,
				ThreadTS:  interaction.Message.ThreadTs,
				UserTeam:  interaction.User.TeamID,
				UserID:    interaction.User.ID,
				UserName:  interaction.User.Username,
				Teams:     interaction.teams(),

				ResponseURL: interaction.ResponseURL,
			}

			handling.Go(func() {
				defer recovery.Log("[slack/interactions] handling an action")
				var handlerErr error
				switch {
				case strings.HasPrefix(a.ActionID, approvalPrefix):
					handlerErr = ctrl.HandleTaskApproval(context.Background(), a)
				case strings.HasPrefix(a.ActionID, permissionPrefix):
					handlerErr = ctrl.HandleMCPPermission(context.Background(), a)
				default:
					zlog.Warn().Str("actionID", a.ActionID).Msg("[slack/interactions] unknown action_id prefix")
				}
				if handlerErr != nil {
					zlog.Error().Err(handlerErr).Str("actionID", a.ActionID).Msg("[slack/interactions] handler error")
				}
			})
		}
	})
}

// What the web app's /slack/callback page is told of a return that connects
// nothing. It has a sentence for each, so a crafted link cannot put its own
// words there.
const (
	returnCancelled = "cancelled"
	returnExpired   = "expired"
	returnFailed    = "failed"
)

// oauthCallbackHandler sends a person back from Slack on to the web app, which
// finishes the connect with their session: this address gets no session it
// could renew, and a browser that is not signed in has none.
func oauthCallbackHandler(tokenSvc auth.TokenService, baseURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		http.Redirect(w, r, baseURL+"/slack/callback?"+slackReturn(tokenSvc, r.URL.Query()).Encode(), http.StatusTemporaryRedirect)
	})
}

// slackReturn is what the web app is told of Slack's return q: the workspace,
// and what finishes the connect or why nothing does.
func slackReturn(tokenSvc auth.TokenService, q url.Values) url.Values {
	out := url.Values{}
	state, err := tokenSvc.ValidateConnectStateToken(q.Get("state"), slackctrl.ConnectProvider)
	if state.WorkspaceID != "" {
		out.Set("workspace", state.WorkspaceID)
	}
	switch {
	case q.Get("error") == "access_denied":
		out.Set("error", returnCancelled)
	case q.Get("error") != "":
		zlog.Warn().Str("slackError", q.Get("error")).Msg("[slack/oauth] Slack refused a connect")
		out.Set("error", returnFailed)
	case err != nil:
		zlog.Warn().Err(err).Msg("[slack/oauth] invalid state token")
		out.Set("error", returnExpired)
	case q.Get("code") == "":
		out.Set("error", returnFailed)
	default:
		out.Set("code", q.Get("code"))
		out.Set("state", q.Get("state"))
	}
	return out
}

// commandHandler handles Slack Slash Commands (e.g. /t).
func commandHandler(svc slacksvc.Service, ctrl slackctrl.Controller) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}

		if err := svc.VerifyRequest(r, body); err != nil {
			zlog.Warn().Err(err).Msg("[slack/commands] signature verification failed")
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}

		cmd, err := readCommand(r, body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if cmd.command != "/t" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response_type": "ephemeral",
				"text":          "⚠️ Unknown command. Use `/t` to interact with AgentRQ.",
			})
			return
		}

		msg, ephemeral, err := ctrl.HandleSlashCommand(r.Context(), cmd.SlackCommand)
		if err != nil {
			zlog.Error().Err(err).Str("channelID", cmd.ChannelID).Msg("[slack/commands] HandleSlashCommand error")
		}

		respType := "in_channel"
		if ephemeral {
			respType = "ephemeral"
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"response_type": respType,
			"text":          msg,
		})
	})
}

// The action id prefixes of the buttons a press runs.
const (
	approvalPrefix   = "task_respond:"
	permissionPrefix = "task_permission:"
)

// interaction is what the interactions handler reads of Slack's payload.
type interaction struct {
	Type string `json:"type"`
	// Team is where the app is installed, null for an organisation-wide
	// install, which Enterprise names.
	Team struct {
		ID string `json:"id"`
	} `json:"team"`
	Enterprise struct {
		ID string `json:"id"`
	} `json:"enterprise"`
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		TeamID   string `json:"team_id"`
	} `json:"user"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Message struct {
		Ts       string `json:"ts"`
		ThreadTs string `json:"thread_ts"`
	} `json:"message"`
	// ResponseURL answers the press without a token.
	ResponseURL string `json:"response_url"`
	Actions     []struct {
		ActionID string `json:"action_id"`
		Value    string `json:"value"`
		BlockID  string `json:"block_id"`
	} `json:"actions"`
}

// teams are the ids the press names its Slack team by. With no team, as once
// the app is installed organisation-wide, it is the presser's.
func (in interaction) teams() []string {
	team := in.Team.ID
	if team == "" {
		team = in.User.TeamID
	}
	return []string{team, in.Enterprise.ID}
}

// readInteraction reads an interaction from its form's payload field, or
// from the body itself, which some Slack apps send as JSON. The error is
// what Slack is answered.
func readInteraction(r *http.Request, body []byte) (interaction, error) {
	var in interaction
	// Reconstruct request body for form parsing
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := r.ParseForm(); err != nil {
		return in, errParseForm
	}
	payloadStr := r.FormValue("payload")
	if payloadStr == "" {
		// Try body directly (some Slack apps send JSON)
		payloadStr = string(body)
	}
	if err := json.Unmarshal([]byte(payloadStr), &in); err != nil {
		return in, errInvalidInteraction
	}
	return in, nil
}

// slashCommand is what the commands handler reads of Slack's form.
type slashCommand struct {
	command string
	slackctrl.SlackCommand
}

// readCommand reads a slash command's form. The error is what Slack is
// answered.
func readCommand(r *http.Request, body []byte) (slashCommand, error) {
	// Reconstruct request body for form parsing
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := r.ParseForm(); err != nil {
		return slashCommand{}, errParseForm
	}
	return slashCommand{command: r.FormValue("command"), SlackCommand: slackctrl.SlackCommand{
		ChannelID:    r.FormValue("channel_id"),
		Text:         r.FormValue("text"),
		TeamID:       r.FormValue("team_id"),
		EnterpriseID: r.FormValue("enterprise_id"),
	}}, nil
}
