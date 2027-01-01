// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package eventinstruction builds the "publish this event when you finish"
// text appended to a task body.
//
// Three call sites need this string — the REST createTask handler, and the
// event consumer's trigger and workflow-step paths — and they used to build it
// independently, which let the wording drift. Keeping it here means an agent
// sees the same contract however its task was created.
package eventinstruction

import (
	"fmt"
	"strings"
)

// Params describes the publish a task should perform when it finishes.
type Params struct {
	// EventName is the event to publish. Required; without it there is no
	// instruction to give.
	EventName string
	// TaskID is the publishing task's own base62 ID. The agent echoes it back
	// so the server can identify the run from the task itself rather than
	// guessing from session state.
	//
	// This is the only run identifier the agent needs: the task row already
	// carries the workflow and the hop count, so naming the workflow as well
	// would be a second way to say the same thing — and a wrong or stale one
	// would be taken as a request to start a different run.
	TaskID string
	// PayloadGuidelines is optional prose from the event definition.
	PayloadGuidelines string
}

// In reports whether a task's body already carries its own instruction, not
// only one quoted from another task.
func In(body, taskID string) bool {
	return strings.Contains(body, fmt.Sprintf("taskId: %q, payload: ", taskID))
}

// Build returns the instruction to append to a task body, including the leading
// blank line.
//
// The call is spelled out completely — every argument the agent must not invent
// is written literally — because taskId is what identifies the run being
// continued. Leaving it implicit is what made a chain depend on the server
// guessing which task was publishing.
//
// Arguments are ordered fixed-then-free: name and taskId are copied verbatim,
// so they come first and are done with, leaving payload and faq — the only
// parts the agent actually composes — at the end where it can write freely
// without having to step back over values it must not alter.
func Build(p Params) string {
	if p.EventName == "" {
		return ""
	}

	args := fmt.Sprintf("name: %q", p.EventName)
	if p.TaskID != "" {
		args += fmt.Sprintf(", taskId: %q", p.TaskID)
	}
	args += ", payload: \"<what happened, in your words>\", faq: [{q, a}, ...]"

	// The call above lists every argument to pass, so arguments it omits need no
	// mention: spelling out what not to send would only name the thing the agent
	// should never have been thinking about.
	s := fmt.Sprintf("%s{%s}}]", opening, args) + explained
	if p.PayloadGuidelines != "" {
		s += guidelines + p.PayloadGuidelines
	}
	return s
}

const (
	opening = "\n\n[On completion, before marking this task completed: call workspace {action: \"publishEvent\", payload: "
	// oldOpening is how the instruction began until October 2026.
	oldOpening = "\n\n[On completion, before marking this task completed: call publishEvent("
	explained  = "\nCopy name and taskId exactly as written above — taskId is what tells the server which run this continues." +
		"\nWrite the payload yourself. faq is optional: question/answer pairs covering what subscribers are likely to ask —" +
		" tasks triggered by this event can render both."
	guidelines = "\nPayload guidelines: "
)

// Without is body without the task's own instruction, for one that has no
// event to publish any more. What a person wrote behind it stays, and so does
// what guidelines say after an empty line, as the two read the same.
func Without(body, taskID string) string {
	for _, opening := range []string{opening, oldOpening} {
		body = without(body, taskID, opening)
	}
	return body
}

func without(body, taskID, opening string) string {
	for from := 0; ; {
		i := strings.Index(body[from:], opening)
		if i < 0 {
			return body
		}
		start := from + i
		call, rest, _ := strings.Cut(body[start+len(opening):], "\n")
		if !In(call, taskID) {
			from = start + len(opening)
			continue
		}
		rest = strings.TrimPrefix("\n"+rest, explained)
		if strings.HasPrefix(rest, guidelines) {
			_, rest, _ = strings.Cut(rest, "\n\n")
			if rest != "" {
				rest = "\n\n" + rest
			}
		}
		return body[:start] + strings.TrimSuffix(rest, "\n")
	}
}
