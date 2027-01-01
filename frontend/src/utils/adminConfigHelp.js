// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The words the admin config page says of each block, group and setting, by
 * its path in the config: one short sentence, or `{ help, more, unit, empty,
 * short, url, anyNumber }`. `more` opens behind "More", `unit` stands beside the field, `empty`
 * says in the field what leaving it empty, or 0, means, `short` is a text
 * that needs a short field only, `url` one that must be an http(s) address, and
 * `anyNumber` a number that may have a decimal or a minus, which the page
 * refuses in any other described here. A path with no entry says nothing, so a
 * setting a later release adds still appears, only without a description.
 *
 * Every instance of the server reads the same stored config, so where it
 * matters a line says whether a limit is counted by each instance on its own
 * or across all of them.
 */
import { adminConfig } from '../addons';

const PER_INSTANCE = 'Each instance counts only the requests it receives itself.'
const publicReads = (path) => `Every file has a public link. With s3 and a public address set there, the bucket must allow public reads under ${path}/.`
const FILES = 'local is the storage folder, s3 the bucket.'

export const CONFIG_HELP = {
  // The add-ons' blocks first; core's own below.
  ...adminConfig().help,
  history: 'The config in use and the last 25 versions it replaced. Rolling one back makes a new version.',
  license: { help: 'The license the server runs under. A save takes effect at once.', more: 'That is on this instance; the others take it when they restart. A key, for a licensed edition, may limit the accounts and the agents each runs at once.' },

  app: 'Where the server listens and the addresses people and agents reach it at.',
  'app.port': 'The port each instance listens on for HTTP.',
  'app.sslPort': { help: 'The port each instance listens on for HTTPS when SSL is on.', empty: '443' },
  'app.baseUrl': { url: true, help: 'The public address of the web app.', more: 'Such as https://agentrq.example.com. Links in emails, sign-in redirects and agent setup commands are built from it. With regions, leave it empty to use this region\'s own address.' },
  'app.domain': { help: 'The domain the app is served on.', more: 'Such as agentrq.example.com. Requests for other hosts are refused, and agents reach the MCP servers at mcp.<domain>.' },
  'app.basePath': { help: 'A path prefix, such as /agentrq, when a proxy serves the app under one.', empty: 'None, served at the root' },
  'app.cookieSecure': { help: 'true sends the sign-in cookie only over HTTPS, false over HTTP too.', empty: 'As the SSL setting' },
  'app.proxyDomain': { help: 'Another host a reverse proxy reaches the app at.', more: 'Such as example.com. It is accepted like the domain.', empty: 'None' },
  'app.allowedHosts': { help: 'Other hosts the web app is served at, comma separated.', more: 'Such as 192.168.1.5 or agentrq.internal. *.example.com allows every subdomain of example.com. Each is accepted like the domain.', empty: 'None' },
  'app.drainDelay': { help: 'How long an instance keeps serving on shutdown, such as 10s.', more: 'Its readiness check fails meanwhile, so a load balancer stops sending it traffic first. 0s stops at once.', short: true },
  'app.termsUrl': { url: true, help: 'The https address of your terms of service.', more: 'With it set, the sign-in and sign-up pages say that whoever goes on agrees to them.', empty: 'None' },
  'app.privacyUrl': { url: true, help: 'The https address of your privacy policy.', more: 'The sign-in and sign-up pages name it together with the terms, so it shows only when those are set too.', empty: 'None' },

  regions: { help: 'Separate deployments of the server that a person chooses between when they sign up.', more: 'Each has its own database. With none listed, nobody is asked to choose.' },
  'regions.list': 'Enter the same list on every region\'s server. It must include the region this server is in.',
  'regions.list.id': { help: 'Names the region in its host names, such as us.', more: '2 to 20 lowercase letters, digits or -, starting with a letter and not ending in -. app, mcp, www, api, admin and any id ending in mcp are taken.' },
  'regions.list.name': 'What people see when they choose a region. Up to 40 characters.',

  auth: 'How people sign in to the web app.',
  'auth.apiJwtSecret': { help: 'Signs people\'s sessions. Changing it signs everyone out.', more: 'Required. It also signs terminal and browser tickets and sign-in state.' },
  'auth.mcpJwtSecret': { help: 'Signs the tokens of agents and MCP clients. After a change each needs a new one.', more: 'Required. It also signs OAuth codes and client ids.' },
  'auth.rootLoginEnabled': { help: 'Keeps the form for the root access token on the login page while an add-on signs people in.', more: 'Without one, root sign-in is always on. After a wrong token its address waits 10 minutes. The admin pages sign in with the token either way.' },
  'auth.allowedRedirectDomains': { help: 'Other hosts a sign-in may send people back to, comma separated.', more: 'Such as docs.example.com. Any other host is refused.', empty: 'None' },

  network: 'Which address each client is counted as by the DDoS guard and the rate limits.',
  'network.trustedProxies': { help: 'The proxies whose client address header is believed, comma separated.', more: 'CIDRs or addresses. With none, every client is counted as the address that connected, so behind a proxy every client counts as the proxy.', empty: 'None' },
  'network.clientIpHeader': { help: 'The header a trusted proxy puts the client\'s address in.', more: 'X-Real-IP, X-Forwarded-For (read from the right) or CF-Connecting-IP.' },

  ssl: 'HTTPS certificates the server obtains and renews on its own.',
  'ssl.enabled': { help: 'Serves HTTPS, which needs port 80 open to the internet.', more: 'Certificates are obtained and renewed automatically. Turn it off when a proxy in front ends HTTPS.' },
  'ssl.cacheDir': 'The folder certificates are kept in on each instance.',
  'ssl.letsencryptEmail': { help: 'Told about renewal problems by the certificate authority.', empty: 'admin@<domain>' },
  'ssl.s3': { help: 'A private bucket several instances share their certificates through.', more: 'Each then uses the same certificate instead of obtaining its own. Needed with several instances behind a load balancer. Separate from the S3 section.' },
  'ssl.s3.enabled': 'Looks for a certificate in the bucket before obtaining one, and saves each new one there.',
  'ssl.s3.endpoint': { url: true, help: 'The address of the S3-compatible store.', empty: 'AWS, in the region below' },
  'ssl.s3.accessKey': { help: 'The access key for the bucket.', more: 'With neither key set, the server signs in with its own AWS credentials, such as an IAM role.' },
  'ssl.s3.secretAccessKey': 'Belongs to that access key.',
  'ssl.s3.region': 'The bucket\'s region.',
  'ssl.s3.bucket': 'Keep it private: it holds the private keys.',

  ddos: { help: 'Blocks a client address that sends too many requests in one second.', more: `The settings apply on every instance. ${PER_INSTANCE}` },
  'ddos.enabled': 'Turns the guard on for every instance.',
  'ddos.maxRequestsPerSecond': { help: 'What one client address may send to one instance.', more: 'A first visit to the web app is about 35 requests, so keep it well above that. While the rate limit is on, each agent with a valid token is counted on its own.', unit: 'requests a second' },
  'ddos.blockDuration': { help: 'How long an instance refuses a client after it goes over, such as 1m.', more: 'Other instances keep serving that client.', short: true },

  ratelimit: { help: 'Limits the requests of each client address, each signed-in user and each agent in a window of time.', more: `The settings apply on every instance. ${PER_INSTANCE}` },
  'ratelimit.enabled': 'Turns the limits on for every instance.',
  'ratelimit.maxPerIP': { help: 'What one address may send to one instance. Its agents are left out.', unit: 'requests a window' },
  'ratelimit.maxPerUser': { help: 'What one signed-in user may send to one instance. Their agents are left out.', unit: 'requests a window' },
  'ratelimit.maxPerAgent': { help: 'What one agent, one user\'s in one workspace, may send to one instance.', unit: 'requests a window', empty: 'As the limit per user' },
  'ratelimit.maxPerUserAgents': { help: 'What all agents of one user together may send to one instance.', more: 'With a low limit per user, set this too: one user\'s browser and agents together may otherwise send 6 times that.', unit: 'requests a window', empty: '5 times the limit per user' },
  'ratelimit.window': { help: 'How long each window is, such as 60s.', short: true },

  smtp: 'The mail server email is sent through, such as team invitations.',
  'smtp.enabled': 'Sends email through the server below. Off, no email is sent.',
  'smtp.host': 'The mail server\'s host name.',
  'smtp.port': 'Usually 587.',
  'smtp.username': 'The user to sign in to the mail server as.',
  'smtp.password': 'Belongs to that user.',
  'smtp.from': 'The sender email shows, such as AgentRQ <no-reply@example.com>.',

  slack: 'Lets workspaces connect to Slack, so their tasks and agent messages show up there.',
  'slack.enabled': 'Turns the Slack app on.',
  'slack.signingSecret': 'Proves a request came from Slack. On the app\'s Basic Information page.',
  'slack.appId': 'The Slack app\'s ID.',
  'slack.clientId': 'The Slack app\'s OAuth client ID.',
  'slack.clientSecret': 'Belongs to that client ID.',

  githubApp: { help: 'A GitHub App of this server\'s own, so people can import skills from their private repositories.', more: 'Each person installs it on the repositories they choose; nothing else can be read.' },
  'githubApp.enabled': 'Offers "Connect GitHub" beside skill imports.',
  'githubApp.appId': 'The App ID, on the GitHub App\'s General page.',
  'githubApp.slug': 'The app\'s name in its public link, github.com/apps/<slug>.',
  'githubApp.clientId': 'The GitHub App\'s client ID.',
  'githubApp.clientSecret': 'Generated on the GitHub App\'s General page.',
  'githubApp.privateKey': 'Generated on that page: paste the whole .pem file.',
  gitlabApp: { help: 'The GitLab skills are imported from, and an OAuth application on it.', more: 'The application is this server\'s own. With it, people can connect GitLab and import from their private projects.' },
  'gitlabApp.enabled': 'Offers "Connect GitLab" beside skill imports. Off, public projects can still be imported.',
  'gitlabApp.host': { help: 'The GitLab host import links may name, such as gitlab.example.com:8443.', more: 'Public imports read it even while connecting is off. A connection made to another host is not used.' },
  'gitlabApp.clientId': { help: 'The Application ID of the OAuth application.', more: 'Registered under Edit profile > Applications on that GitLab, or by an admin for the instance, with the read_api scope.' },
  'gitlabApp.clientSecret': 'The OAuth application\'s Secret.',

  webPush: 'Notifications sent to people\'s browsers and phones.',
  'webPush.vapidPublicKey': 'The public key of the VAPID key pair browsers subscribe with.',
  'webPush.vapidPrivateKey': 'The private key of that pair.',
  'webPush.subscriber': 'A contact for push services, as mailto:you@example.com or a URL.',

  storage: 'Where files are kept on disk, and for how long.',
  'storage.dir': { help: 'The folder for files kept locally. Must be writable.', more: 'Each instance uses its own disk, so with several instances choose s3 storage or a shared folder.' },
  'storage.attachmentRetentionPeriod': { help: 'How long task attachments are kept, such as 7d.', short: true },
  'storage.attachmentMaxMb': { help: 'The largest file of a task, a message or a Pano doc. From 1 to 16.', more: 'All files sent together may be little more. A larger file takes more of the server\'s memory while it is stored. A load balancer or proxy in front must take requests of a third more, plus 1 MB.', unit: 'MB' },

  s3: 'An S3-compatible store, used by every section set to s3 storage.',
  's3.endpoint': { url: true, help: 'The address of the store.', empty: 'AWS, in the region below' },
  's3.accessKey': { help: 'The access key for the bucket.', more: 'With neither key set, the server signs in with its own AWS credentials, such as an IAM role.' },
  's3.secretAccessKey': 'Belongs to that access key.',
  's3.region': 'The bucket\'s region.',
  's3.bucket': 'Once set, sign-in pictures are kept here too.',
  's3.publicUrl': { url: true, help: 'The base of public links to the bucket, such as a CDN.', more: 'With none, links go through this server, and the bucket can stay private.', empty: 'None, links go through this server' },

  artifacts: 'Where task attachments are kept.',
  'artifacts.storage': { help: FILES, more: publicReads('artifacts') },

  skills: 'Where skill files are kept, and how large a skill may be.',
  'skills.storage': { help: FILES, more: publicReads('skills') },
  'skills.maxFileSize': { help: 'The largest one skill file may be. A larger one is refused, never cut short.', unit: 'bytes', empty: '98304' },
  'skills.maxFiles': { help: 'The most files one skill may have.', unit: 'files', empty: '256' },

  memory: 'Workspace memory: the notes agents keep between tasks.',
  'memory.maxFileSize': { help: 'The largest one memory may be. Up to 131072.', unit: 'bytes', empty: '16384' },

  pano: 'The Pano: markdown docs shared by every workspace of an account.',
  'pano.storage': { help: FILES, more: publicReads('pano') },
  'pano.defaultTtlDays': { help: 'How long a doc lives after its last save when its writer does not say.', more: 'Never longer than the most days a doc may live. Left empty, as long as that.', empty: 'As the max' },
  'pano.maxTtlDays': { help: 'The most a doc may live after its last save. A save asking for more is refused.', empty: '365' },

  hooks: 'Hooks turn requests from outside services, such as a CI, into events.',
  'hooks.storage': { help: FILES, more: 'In the bucket they are under hooks/. They are never public.' },
  'hooks.allowUserHooks': 'Lets every account upload hooks of its own. Off, only the built-in hooks the root user registers are available.',
  'hooks.deliveryRetention': { help: 'How long a delivery is kept, such as 7d. At least 1d.', more: 'It is kept for its log, a replay and spotting repeats.', short: true },
  'hooks.maxPayloadSize': { help: 'The largest event payload a hook may write. From 1024 to 1048576.', unit: 'bytes' },

  machines: 'Machines running agentrqd for an account.',
  'machines.maxSessions': { help: 'The most agents one account may run on one machine.', more: 'A machine page can set a lower cap, never a higher one. Counted across all instances. An older agentrqd may hold a machine lower with its own settings until it is updated.', unit: 'agents a machine', empty: 'No cap' },
  account: 'Who may sign up, and what an account may do with its own data.',
  'account.maxExportsPerDay': { help: 'How often one account may download all its data, from Settings › Profile.', more: 'In any 24 hours, counted across all instances. Each download is emailed to the account when SMTP is set up.', unit: 'times a day', empty: 'No cap' },
  'account.maxImportsPerDay': { help: 'How often one account may import such a file, from Settings › Profile.', more: 'In any 24 hours, counted across all instances. Checking a file is not counted.', unit: 'times a day', empty: 'No cap' },
  'account.importMaxMb': { help: 'The largest such file, as it is uploaded. From 1 to 256.', more: 'A larger one takes more of the server\'s memory while it is imported. A load balancer or proxy in front must take uploads of this size too.', unit: 'MB' },
  'account.exportsOff': { help: 'Lets nobody download their account\'s data. Imports go on.', more: 'Settings › Profile then says that you switched it off. Whoever wants to move, or a copy of their data, has to ask you.' },
  'account.teamExportsOff': { help: 'Lets nobody export a team, and leaves teams out of an account\'s file.', more: 'The file\'s notes say so. Needs the Teams add-on.' },
  'account.projectExportsOff': { help: 'Lets nobody export projects: they are left out of an account\'s file and a team\'s.', more: 'The file\'s notes say so. Needs the Projects add-on.' },
  'account.importFileHosts': { help: 'The hosts an import\'s attachments and Pano files are fetched from, comma separated.', more: 'In full, such as files.example.com: the old server\'s, and its bucket\'s when its links lead there. Only by https, and never from a private address. Empty, no file is fetched.' },
  'account.importMaxFiles': { help: 'How many of those files one import may have. From 1 to 100000.', more: 'Whoever has more imports the same file again, and gets the next ones.', unit: 'files' },
  'account.importFilesMaxMb': { help: 'How much of those files one account may get.', more: 'In any 24 hours, counted across all instances. Somebody who has more imports the same file again a day later, and gets the rest.', unit: 'MB a day' },

  'account.signUpsOff': { help: 'Makes no new accounts, however somebody signs in. Takes effect after a restart.', more: 'Whoever has an account signs in as before. An invitation sent before the restart still lets its address sign up; one sent later does not. The sign-in and sign-up pages say so.' },
  'account.signUpUrl': { url: true, help: 'The https address to send people to who have no account here, such as https://app.example.com.', more: 'The sign-in and sign-up pages show it while sign-ups are off.', empty: 'None' },

  mcp: 'The MCP servers agents connect to.',
  'mcp.openaiAppsChallenge': { help: 'The domain verification token for an OpenAI plugin submission.', more: 'Served at /.well-known/openai-apps-challenge. With none, that address answers 404.', empty: 'None' },

  sentry: { help: 'Server panics reported to Sentry.', more: 'Each with the server\'s version as its release and its ENV as its environment. Request bodies, cookies and auth headers are never sent.' },
  'sentry.enabled': 'Reports server panics only, not log lines.',
  'sentry.dsn': { help: 'The Sentry project\'s DSN. Required when enabled.', more: 'Such as https://<key>@o0.ingest.sentry.io/<project>.' },
  sentryFrontend: { help: 'The web and desktop app\'s errors reported to Sentry, through this server.', more: 'Each with the app\'s version as its release and the server\'s ENV as its environment.' },
  'sentryFrontend.enabled': 'Reports the app\'s errors.',
  'sentryFrontend.dsn': { help: 'The Sentry project\'s DSN. Required when enabled.', more: 'Usually a project apart from the server\'s.' },

  prometheus: 'HTTP request and live connection metrics for Prometheus, at /metrics.',
  'prometheus.enabled': 'Serves /metrics to a scrape that carries the token.',
  'prometheus.token': { help: 'Exactly 32 characters. Required when enabled.', more: 'A scrape passes it as /metrics?prometheus_token=<token>; any other gets 404.' },

  telemetry: 'Where the actions people and agents take are recorded.',
  'telemetry.database': { help: 'Stores each action, with its account and workspace, for the stats pages.', more: 'Off, nothing new is stored and the stats stop growing; what is stored stays.' },
  'telemetry.prometheus': { help: 'Counts each action on /metrics by its name only, never an account or workspace.', more: 'Needs Prometheus enabled.' },

  pubsub: 'Messages passed between the parts of one instance.',
  'pubsub.maxDurationForSubscriberToReceive': { help: 'How long a message waits for a busy receiver to take it, such as 5s.', short: true },
}

/** What is said of the setting, group or block at path: `{ help, more, unit, empty, short, url, anyNumber }`, each if there is one. */
export function configWords(path) {
  const words = CONFIG_HELP[path]
  return typeof words === 'string' ? { help: words } : words ?? {}
}
