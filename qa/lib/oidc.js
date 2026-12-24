// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { createServer } from 'node:http'

/**
 * An OpenID Connect provider for a test, on a port of its own: its sign-in
 * page sends straight back with a code, as whoever `provider.email` is then.
 */
export async function startOidc(email) {
  const provider = { email }
  const server = createServer((req, res) => {
    const url = new URL(req.url, provider.issuer)
    const json = (body) => res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(body))
    if (url.pathname === '/.well-known/openid-configuration') {
      return json({ issuer: provider.issuer, authorization_endpoint: `${provider.issuer}/authorize`, token_endpoint: `${provider.issuer}/token`, userinfo_endpoint: `${provider.issuer}/userinfo` })
    }
    if (url.pathname === '/authorize') {
      const back = new URL(url.searchParams.get('redirect_uri'))
      back.search = new URLSearchParams({ code: 'c1', state: url.searchParams.get('state') })
      return res.writeHead(302, { Location: String(back) }).end()
    }
    if (url.pathname === '/token') return json({ access_token: 'at', token_type: 'Bearer' })
    if (url.pathname === '/userinfo') return json({ sub: provider.email, email: provider.email, email_verified: true })
    res.writeHead(404).end()
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  provider.issuer = `http://127.0.0.1:${server.address().port}`
  provider.close = () => new Promise((resolve) => server.close(resolve))
  return provider
}
