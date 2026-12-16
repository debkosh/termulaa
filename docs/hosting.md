# Run your own termulaa server

termulaa works on its own machine and network without a server. This is the
one that machines and phones meet at when they are not on the same network:
one program and one folder, in [`relay/`](../relay). Terminals and agents'
messages pass through it unencrypted, and it stores neither, so run it where you trust the machine. Notifications stay
encrypted to the phone.

```sh
git clone https://github.com/debkosh/termulaa && cd termulaa
build/build.sh relay          # dist/<os>/termulaa-relay-<arch>-v<version>
termulaa-relay user add asha
termulaa-relay serve
```

Open http://127.0.0.1:8585, sign in, and press **Add a machine**.

Or with Docker:

```sh
docker build -t termulaa-relay -f relay/Dockerfile .
docker run -d --name termulaa-relay -p 8585:8585 -v termulaa-relay:/data \
  -e TERMULAA_RELAY_URL=https://termulaa.example.com termulaa-relay
docker exec -it termulaa-relay termulaa-relay user add asha
```

## On a domain

Put a proxy that does HTTPS in front, and tell the server the address people
use. Machines and phones are given this address, so it has to be right:

```sh
termulaa-relay serve --url https://termulaa.example.com
```

With [Caddy](https://caddyserver.com) the whole proxy is:

```
termulaa.example.com {
	reverse_proxy 127.0.0.1:8585
}
```

Another proxy must pass `Host` and WebSockets, set `X-Forwarded-Proto` and
`X-Forwarded-For`, not buffer, and allow long connections and uploads (nginx:
`proxy_buffering off`, `proxy_read_timeout 3600s`, `client_max_body_size 64m`).
Password sign-in is not rate limited; limit `/auth/local` and `/api/auth/login`
in the proxy if the server faces the internet.

## Users

`termulaa-relay user add|passwd|disable|enable NAME` and `termulaa-relay user
list`. There is no sign-up page.

Someone who signs in a new way, such as Google after a password, gets the account that already has
their verified email or phone number. For an account with a password, say what its email is with
`termulaa-relay user email NAME EMAIL`.

To let people sign in with an OpenID Connect provider (Google, Keycloak, Okta,
Logto or any other), set `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID` and
`OIDC_CLIENT_SECRET`, and register `https://termulaa.example.com/auth/callback`
there. Anyone that provider signs in gets an account, so limit who it lets in.
Local users still sign in at `/auth/local`.

## Data and backups

Everything is in `~/.termulaa-relay` (`--data DIR` or `TERMULAA_RELAY_DATA` to
change it):

| File | Without it |
|---|---|
| `relay.db` | users, paired phones, channels and the list of machines are gone |
| `machines.key` | every machine has to be added again |
| `session.key` | people sign in again |

Anyone with `machines.key` can pose as any machine, so keep copies as safe as
the server. `termulaa-relay backup FILE` copies the database while the server
runs.
