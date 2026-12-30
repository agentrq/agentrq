// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

// Numbers answers an account's number, which goes up when somebody leaves it.
// A launched agent's token carries the number of its time and is refused once
// it is raised, so a copy that person took away opens nothing. A token a person
// was given says so instead (Claims.ByHand) and goes on holding.
type Numbers interface {
	// Of is the account's number, by its base62 id: 0 until somebody leaves.
	Of(account string) int64
	// Raised is closed once the account's number is above number.
	Raised(account string, number int64) <-chan struct{}
}

// retired reports whether claims are of a token its account's number ended.
// A member's is none of those: no launch makes one, and it ends with their
// membership.
func (s *tokenService) retired(claims *Claims) bool {
	return s.numbers != nil && !claims.ByHand && claims.Member == "" && claims.Number < s.numbers.Of(claims.Subject)
}
