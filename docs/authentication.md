# Authentication

Who can open the web admin and each environment's `/_admin` page. T3 Code itself, at `/` on each environment, always
uses its own device pairing and is not affected by anything on this page.

| Mode | Who authenticates users | Choose it when |
|---|---|---|
| [Identity headers](#identity-headers) (default) | A proxy in front of your Gateway | You already run oauth2-proxy, forwardAuth, an ALB or similar |
| [Native OIDC](#native-openid-connect) | The operator | You want the operator to talk to your identity provider directly |

Both modes need the same two facts about each user:

- **A username** that matches `spec.owner` of their environment. Only the owner can open that environment's `/_admin`.
- **Their groups.** Only members of `--admin-group` can open the web admin.

## Identity headers

The default (`--auth-mode=headers`). The operator and each `/_admin` sidecar trust these request headers:

| Flag | Default | Contains | Used by |
|---|---|---|---|
| `--user-header` | `X-Forwarded-User` | The username | Web admin and `/_admin` |
| `--groups-header` | `X-Forwarded-Groups` | Groups, split on `--groups-separator` (`,`) | Web admin only |

Your auth layer must set these headers itself and strip any copies a client sends. Never expose the environment pods
or the operator's web port without it. See [Security model](security.md).

### Traefik forwardAuth

[`examples/traefik-forwardauth`](../examples/traefik-forwardauth) is a complete overlay. It:

1. Adds `--traefik-forward-auth-url`, so the operator creates a forwardAuth Middleware in every environment namespace
   and attaches it to `/_admin`.
2. Creates the same Middleware for the web admin and attaches it to the `t3code-operator-web` route.

Point both addresses at your auth service, such as oauth2-proxy or an identity provider's outpost. The headers it
returns must match `--user-header` and `--groups-header` and the Middleware's `authResponseHeaders`. The example
uses `X-Forwarded-User` and `X-Forwarded-Groups`. oauth2-proxy with `--set-xauthrequest` returns
`X-Auth-Request-User` and `X-Auth-Request-Groups` instead, so change all three to match.

When you remove `--traefik-forward-auth-url`, the operator detaches the filter from each environment route and
deletes the `t3code-auth` Middleware if that environment controls it. The overlay manages the web admin Middleware
separately.

### AWS Application Load Balancer

An ALB that authenticates with OIDC sends the user's identity in `x-amzn-oidc-identity`:

```yaml
- --user-header=x-amzn-oidc-identity
```

Use a header your setup derives from the ALB's claims instead if that doesn't match your owners. The ALB sends no
groups header, so web admin access needs something that derives `--groups-header` from the `x-amzn-oidc-data` claims.

If the ALB sends traffic straight to the pods (IP targets), admit its subnets:

```yaml
- --ingress-cidr=10.0.0.0/24
- --ingress-cidr=10.0.1.0/24
```

Setting only CIDRs drops the default gateway namespace from the environment NetworkPolicy. If the ALB forwards to an
in-cluster gateway instead, leave the CIDRs out and keep `--ingress-namespace` pointed at the gateway's namespace.

### Other authenticators

Anything that sets trusted headers works. Change `--user-header` and `--groups-header` to match, for example
`X-Auth-Request-User` and `X-Auth-Request-Groups` from oauth2-proxy with `--set-xauthrequest`, as the
[quickstart overlay](../examples/quickstart/kustomization.yaml) does.

## Native OpenID Connect

With `--auth-mode=oidc`, the operator signs users in to both the web admin and every `/_admin` page using one
confidential client. Start from [`examples/oidc`](../examples/oidc/kustomization.yaml).

### 1. Register the client

At your identity provider:

- Register the exact callback `https://<web admin host>/oauth/callback`, for example
  `https://t3.example.com/oauth/callback`.
- Enable the authorization code flow with S256 PKCE, a client secret and asymmetric ID token signing.
- Grant access to every environment owner, not only administrators. Only members of `--admin-group` can use the web
  admin.

### 2. Map the claims

The operator reads the ID token directly and does not call UserInfo.

| Claim | Flag | Default | Requirement |
|---|---|---|---|
| Username | `--oidc-username-claim` | `preferred_username` | A string matching `spec.owner`. Use a unique identifier that can't be reassigned. If you use `email`, the token must include `email_verified: true`. |
| Groups | `--oidc-groups-claim` | `groups` | A string array of group names. A missing claim grants no web admin access. |

Request extra scopes with `--oidc-scopes` (default `profile email`, plus `openid`). Add `groups` if your provider
needs it.

### 3. Create the Secret

Create a Secret named `t3code-oidc` in the operator namespace, ideally from your secret manager:

| Key | Value |
|---|---|
| `client-secret` | The client secret from your provider |
| `session-key` | Standard base64 text of 32 random bytes, independent of the client secret. This text is the Secret's string value; if you write `data:` by hand, base64-encode it again. |

```sh
kubectl -n t3code-operator create secret generic t3code-oidc \
  --from-literal=client-secret='<client secret>' \
  --from-literal=session-key="$(openssl rand -base64 32)"
```

Restart the operator after rotating either value. Only the operator receives this Secret; environment pods never do.

### 4. Configure the operator

Set the issuer, client ID and redirect URL in the overlay:

```yaml
- --auth-mode=oidc
- --oidc-issuer=https://auth.example.com/application/o/t3code/
- --oidc-client-id=t3code-operator
- --oidc-redirect-url=https://t3.example.com/oauth/callback
```

Use HTTPS throughout and preserve the public Host header. Environment pods must be able to reach the operator's
public HTTPS URL and trust its certificate. Keep callback query strings and authentication cookies out of access logs.

### Switch an existing install to OIDC

1. Upgrade pinned (`spec.version`) and custom (`spec.image`) environments to an image whose sidecar supports OIDC.
   Older sidecars can't start in OIDC mode, and the environment becomes unavailable.
2. Switch from your header overlay to the OIDC overlay. This recreates every environment pod.
3. Once the new pods are ready, remove external authentication from the admin routes.

Don't combine OIDC mode with `--traefik-forward-auth-url`. To roll back, restore external protection first, then
switch back to header mode.

### Sessions

- The operator keeps an encrypted, host-only session cookie. Sessions last `--session-duration` (15 minutes by
  default) or until the ID token expires, whichever comes first.
- When a session expires, the next page visit starts a fresh sign-in, usually without a prompt while the provider
  session is still active. A form submitted after expiry is rejected and must be retried.
- Changes at the provider, such as group removals, take effect the next time it issues a token. There is no immediate
  revocation or logout propagation.
- Sessions survive an operator restart as long as the session key and settings stay the same.

### How `/_admin` sign-in works

Opening `/_admin` redirects through the operator. It checks the user is the current owner and issues a browser-bound,
single-use code valid for up to one minute. The sidecar redeems the code with the operator over HTTPS and sets its own
cookie, scoped to `/_admin` and expiring with the operator session. A sidecar restart repeats the handoff.

Pending codes live in the operator's memory, so keep one operator replica. If it restarts during a handoff, reopen
`/_admin`.

See also: [Security model](security.md) · [Operator flags](reference/operator-flags.md#authentication)
