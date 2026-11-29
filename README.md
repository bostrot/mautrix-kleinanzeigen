# mautrix-kleinanzeigen

A Matrix bridge for [Kleinanzeigen](https://www.kleinanzeigen.de) (formerly eBay Kleinanzeigen) built with [mautrix-go](https://github.com/mautrix/go) and modelled after [mautrix-mattermost](../mattermost-bridge).

## Features

- Bridges Kleinanzeigen private messages (conversations) to Matrix rooms
- Two login methods:
  - **Email & Password** — standard Kleinanzeigen account login
  - **Browser Cookie** — paste `i` + `kaz.ssid` cookies for SSO/Google/Apple accounts
- HTTP polling for new messages (configurable interval, default 10 s)
- Backfill of conversation history on first sync
- Ghost users for Kleinanzeigen counterparts (display name + avatar)

## Setup

### Prerequisites

- Go 1.22+
- A Matrix homeserver with appservice support (e.g. Synapse, Dendrite, or Beeper's hungryserv)

### Build

```sh
chmod +x build.sh
./build.sh
```

### Configure

```sh
cp example-config.yaml config.yaml
# Edit config.yaml as needed (poll interval, etc.)
```

Generate the appservice registration:

```sh
./mautrix-kleinanzeigen -c config.yaml -r registration.yaml --generate-registration
```

Register `registration.yaml` with your homeserver, then start the bridge:

```sh
./mautrix-kleinanzeigen -c config.yaml -r registration.yaml
```

### Login

In your Matrix client, start a DM with the bridge bot (`@sh-kleinanzeigen-bot:your.server`) and use the login command:

```
!bridge login
```

Follow the interactive prompts to choose email/password or cookie login.

## Development

Hot-reload with [air](https://github.com/cosmtrek/air):

```sh
air
```

Docker:

```sh
docker build -t mautrix-kleinanzeigen .
docker run -v $(pwd)/config.yaml:/app/config.yaml \
           -v $(pwd)/registration.yaml:/app/registration.yaml \
           mautrix-kleinanzeigen
```

## API Notes

The bridge primarily uses the Kleinanzeigen Messagebox gateway seen in browser traffic:

- Base: `https://gateway.kleinanzeigen.de/messagebox/api`
- Auth: Browser session cookies (`i` + `kaz.ssid`) are the most reliable method

It keeps compatibility fallbacks for older REST paths under `https://api.kleinanzeigen.de/api` where possible.

Key gateway endpoints used:

| Purpose | Endpoint |
|---------|----------|
| List conversations | `GET /users/{userID}/conversations?page={n}&size={m}` |
| Conversation detail/messages | `GET /users/{userID}/conversations/{conversationID}` |
| Send message | `POST /users/{userID}/conversations/{conversationID}` |
| Mark read | `POST /users/{userID}/conversations/read?ids={conversationID}` |
