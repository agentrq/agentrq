// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

// SignInMovesNotice tells an operator, one release ahead, what happens to the
// sign-in providers. The admin config page (adminConfigHelp.js) and the setup
// docs say the same.
const SignInMovesNotice = "In the next minor release, signing in with Google, GitHub and other providers moves to AgentRQ Pro. " +
	"After it, a server without AgentRQ Pro signs in with the root access token only, to a root account of its own. " +
	"That sign-in is off by default: turn on Root login enabled, under Auth on the admin config page, just before that upgrade, as it hides the Google button. " +
	"Set a strong AGENTRQ_AUTH_ROOT_ACCESS_TOKEN of your own first: its default is public, and an empty one signs nobody in. " +
	"Accounts and their data stay in the database. " +
	"To keep everyone signing in, move to AgentRQ Pro before that upgrade. " +
	"A server that already has AgentRQ Pro turns on its sign-in add-on before that upgrade. " +
	"The admin sign-in's own provider, MCP sign-in and agents are not affected."

// SignInProviders names the providers people can sign in with, given the
// Google and GitHub client ids and the others: never an id or a secret.
func SignInProviders(googleClientID, githubClientID string, others []OAuth2Provider) []string {
	var names []string
	if googleClientID != "" {
		names = append(names, "Google")
	}
	if githubClientID != "" {
		names = append(names, "GitHub")
	}
	for _, p := range others {
		names = append(names, p.Name)
	}
	return names
}
