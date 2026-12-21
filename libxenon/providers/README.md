# Providers

A provider lets someone think with a subscription they already pay for, such as their ChatGPT
plan, instead of an API key. They sign in in the browser, xenon keeps the sign-in in the app's
secrets, and calls the provider's models with it. Each device signs in on its own.

## A provider entry

Each provider is an entry in `accounts` in `xenon.jsonc`, read into `Config` (`provider.go`), which
says what each field is. Every provider signs in with OAuth and PKCE, coming back to `127.0.0.1`,
and reads the person's email from the OpenID Connect ID token, once it checks out: signed with the
`issuer`'s published keys, from that issuer, for this sign-in's client, not expired, and with the
nonce the sign-in sent. ChatGPT's entry, shortened:

```json
{
  "id": "chatgpt",
  "name": "ChatGPT",
  "signIn": {
    "authorizeUrl": "https://auth.openai.com/api/accounts/authorize",
    "tokenUrl": "https://auth.openai.com/api/accounts/oauth/token",
    "issuer": "https://auth.openai.com",
    "clientId": "dynamic_agent_client",
    "scopes": ["openid", "email", "offline_access"],
    "callbackPort": 1455,
    "callbackPath": "/auth/callback"
  },
  "api": { "baseUrl": "https://api.openai.com/v1", "style": "responses", "catalog": "openai" },
  "models": { "url": "https://api.openai.com/v1/models", "list": "models", "id": "slug" }
}
```

## Adding one

Add an entry to `accounts`. Its `id` becomes the provider the apps pass to the `model` call, so it
mustn't be one of catwalk's, and a model it offers shows only if catwalk lists it under
`api.catalog`. If the provider needs something the fields can't say, add a small hook in
`signin.go` or `token.go`, named for what it does.

## For the apps

`accounts` lists every account, `account.signIn {"provider"}` signs in (it can take minutes, so
call it off the UI thread), `account.cancel` ends any sign-in under way, and
`account.signOut {"provider"}` signs out. The event `account` sends
`{"provider", "name", "email"?, "problem"?}` whenever one changes. To think with an account, pass
one of its models to the `model` call with no key, such as `{"provider":"chatgpt","name":"gpt-5.5"}`.
