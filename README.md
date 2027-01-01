# mautrix-kleinanzeigen

A Matrix bridge for [Kleinanzeigen](https://www.kleinanzeigen.de) chats, built on
[mautrix-go](https://github.com/mautrix/go) bridgev2 (modelled after
[mautrix-mattermost](https://github.com/bostrot/mautrix-mattermost)).

## Features

- One Matrix room per Kleinanzeigen conversation, named after the other person
  and the ad; the topic has the ad title, price, status and link, the avatar is
  the ad picture
- Text and pictures both ways (pictures are sent as JPEG, like the website does)
- Read markers: reading a room in Matrix marks the conversation read on
  Kleinanzeigen
- Backfill of the conversation history, and of anything missed while the bridge
  was down
- New conversations and messages are found by polling the inbox (configurable
  interval, exponential backoff on errors)
- The website session is renewed automatically and rotated cookies are stored
- Login:
  - **Sign in on Kleinanzeigen**: a cookies login step. Clients with a web view
    (Sennit, Beeper) open the Kleinanzeigen login page and hand the session to
    the bridge, captcha and 2FA included. The bot's `login` command asks for the
    cookies instead.
  - **E-mail and password**: the website's Auth0 login as plain form posts, with
    a code step for accounts that have one. Kleinanzeigen may answer with a
    captcha or block automated logins from an IP range; use the browser login
    then.
  - **Paste session cookie**: the `refresh_token` cookie of www.kleinanzeigen.de.
- The bridgev2 provisioning API (`/_matrix/provision/v3/...`) for in-app logins

Kleinanzeigen has no typing indicators, read receipts of the other person,
edits, replies, reactions or deletes, so neither does the bridge.

## How it talks to Kleinanzeigen

The website keeps its session in two HttpOnly cookies on www.kleinanzeigen.de:
`access_token` (a day) and `refresh_token` (a year). With them,
`GET https://www.kleinanzeigen.de/m-access-token.json` returns a short-lived
bearer JWT in the `Authorization` response header (and renews `access_token`).
The messagebox API takes that token:

| Purpose | Endpoint (on `https://gateway.kleinanzeigen.de/messagebox/api`) |
|---------|----------|
| Inbox | `GET /users/{userId}/conversations?page={n}&size={m}` |
| Conversation with all messages | `GET /users/{userId}/conversations/{id}?contentWarnings=true` |
| Send text | `POST /users/{userId}/conversations/{id}` with `{"message": "…"}` |
| Send pictures | same, multipart: `attachment` parts + a `message` JSON part |
| Mark read | `POST /users/{userId}/conversations/read?ids={id}` |
| Picture | `GET /users/{userId}/conversation-attachments?messageId=…&filename=…` |

Requests carry `X-ECG-USER-AGENT: messagebox-1`. The user ID is the
`https://www.kleinanzeigen.de/user_id` claim of the token.

## Setup

```sh
./build.sh                                  # or: docker build -t mautrix-kleinanzeigen .
./mautrix-kleinanzeigen -e                  # writes config.yaml
# edit config.yaml: homeserver, appservice, permissions, network section
./mautrix-kleinanzeigen -g                  # writes registration.yaml
```

Register `registration.yaml` with the homeserver and start the bridge:

```sh
./mautrix-kleinanzeigen -c config.yaml -r registration.yaml
```

Recommended bridge settings: `backfill.enabled: true`, and
`provisioning.shared_secret` / `allow_matrix_auth` for in-app logins.

The network section (see `example-config.yaml`):

- `poll_interval` (default `15s`) and `max_backoff` (default `5m`)
- `conversation_limit`: how many of the newest conversations get a room right
  after login (default 30, 0 = all); older ones get one when a message arrives
- `send_allowlist`: limit writing (messages, read markers) to some
  conversations, by conversation ID, user ID or name of the other person; empty
  allows all
- `network_icon`: MXC URI of the network icon
- `login_check`: make the bridge invite-only. With `url` set, the bridge asks
  that URL before every new sign-in whether the Matrix account may use it
  (`POST {"matrix_user_id", "network": "kleinanzeigen"}`, `Authorization:
  Bearer <token>`, answer `{"allowed": true|false}`); a "no", an error or no
  answer refuses the sign-in. Existing logins are not affected. Empty `url`
  (default) = no check

### Login

DM the bridge bot (`@kleinanzeigenbot:your.server`) and send `login`, or use a
client that supports bridge logins (Sennit: Settings → Bridges → Kleinanzeigen).

## Development

```sh
go test -tags goolm ./...
air            # hot reload
```

## Chat
Questions or ideas? Join the Matrix room for all bostrot projects: [#bostrot:matrix.aachen.dev](https://matrix.to/#/#bostrot:matrix.aachen.dev). Please report bugs as issues.

## License

Apache-2.0, see [LICENSE](LICENSE).
