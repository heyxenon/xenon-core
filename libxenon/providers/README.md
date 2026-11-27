# Providers

A person can think with a subscription they already pay for at a
third-party provider, such as their ChatGPT plan, instead of an API key:
they sign in with that account in the browser, and xenon calls the
provider's models with the sign-in. Each device signs in on its own. To the
apps, each one is an account.

Each provider is an entry in `accounts` in `xenon.json`. ChatGPT is the
first.

```
account.signIn {"provider":"chatgpt"}
└─ Host.OpenURL(the provider's sign-in page) ──► the person signs in
   └─ the browser comes back to 127.0.0.1:<callbackPort><callbackPath>: "You're in", or a short failure page
      └─ tokens ──► Host.SetSecret("account.chatgpt") ──► the event "account" ──► the call answers
a turn of a model from an account's provider
└─ an access token, renewed when it has less than 5 minutes left
   └─ the provider refuses to renew it ──► signed out ──► the event "account" with the problem
```

## For the apps

Each call is `Call(name, args)`, with JSON in and out. Fields marked `?` are
left out when empty.

| Call | Takes | Answers |
|---|---|---|
| `accounts` | `{}` | `[Account]`, one for each provider, signed in or not |
| `account.signIn` | `{"provider"}` | `Account` once the person has signed in in the browser. It can take up to 5 minutes, so call it off the UI thread. A second one for the same provider ends the first |
| `account.cancel` | `{"provider"?}` | `{}`; the `account.signIn` under way fails. With no provider, every one does |
| `account.signOut` | `{"provider"}` | `{}`; signs out here and asks the provider to end the sign-in. If it can't be reached, this device is still signed out and the error says so |
| `models` | `{}` | catwalk's providers, then one for each account signed in here, with no key, listing the account's models that catwalk knows. It fails if they can't be listed |

| Event | Body | When |
|---|---|---|
| `account` | `Account` | A sign-in ends, well or not; someone signs out; the provider refuses to renew the sign-in |

```
Account  {"provider", "name", "email"?, "problem"?}
```

- `name` is what to call the provider, e.g. "ChatGPT".
- `email` is who is signed in; with none, no one is.
- `problem` says why the last sign-in or renewal failed, as a `Word` (see
  the chats README), e.g. `{"word":"account.cancelled","args":{"provider":"ChatGPT"}}`.
  A failed sign-in leaves whoever was signed in before.

The calls fail with a `Word` too. Its `{why}`, when it has one, is plain
text from outside xenon, such as the provider's own error.

To think with an account, pick one of its provider's models from `models`
and pass it to the `model` call, and to `New` as `"model"` at the next
start, with no key:

```
{"provider":"chatgpt","name":"gpt-5.5"}
```

A turn on a device that isn't signed in fails with the word
`account.sign_in_first`.

### Host

| Method | Does |
|---|---|
| `OpenURL(url)` | Shows the sign-in page. An iPhone shows it in its own sheet (`ASWebAuthenticationSession`), so xenon keeps running to hear the browser come back. Close it on the `account` event |
| `Secret(name)` | Returns what `SetSecret` kept under name, or `""` if nothing is |
| `SetSecret(name, secret)` | Keeps a sign-in where only this app can read it: the Android Keystore, the keychain, or the desktop's Secret Service or Credential Manager |

The desktop apps' Go side does all three itself (`internal/desktop`).

## Adding a provider

Add an entry to `accounts` in `xenon.json`. Every provider signs in with
OAuth and PKCE, coming back to 127.0.0.1, and reads the person's email from
the OpenID Connect ID token.

| Field | Is |
|---|---|
| `id` | The model provider it becomes, as in `"model":{"provider":…}`. It mustn't be one of catwalk's |
| `name` | What the person calls it |
| `signIn.authorizeUrl`, `tokenUrl` | The provider's OAuth endpoints |
| `signIn.revokeUrl` | Where signing out ends the sign-in; leave it out if the provider has none |
| `signIn.clientId` | The OAuth client xenon signs in as |
| `signIn.scopes` | The scopes to ask for |
| `signIn.callbackPort`, `callbackPath` | Where the browser comes back to, as the provider allows for this client |
| `signIn.authorizeParams`, `tokenParams` | Anything more the provider needs on the sign-in page, or when trading the code for tokens |
| `signIn.deviceParam` | A sign-in page parameter naming this device, the same at every sign-in, if the provider takes one |
| `signIn.clientPerSignIn` | `true` if the provider makes a client for each sign-in and names it in the callback's `client_id` |
| `signIn.planScope` | A scope the sign-in must grant for xenon to use the plan, if any |
| `api.baseUrl` | The API the tokens are for |
| `api.style` | `responses` or `completions`: OpenAI's Responses or Chat Completions API |
| `api.catalog` | The catwalk provider that lists the same models, which gives their context windows |
| `api.requestFields` | JSON fields set on every request, e.g. `{"store": false}` |
| `api.streamOnly` | `true` if the API takes only streamed requests |
| `models.url` | Lists the account's models: a GET with the sign-in's token, answering JSON |
| `models.list`, `id` | The field holding the list, and each model's field holding its ID |
| `models.where` | Fields a model must have to be offered, e.g. `{"visibility":"list"}` |

A model the account offers shows only if catwalk lists it under `catalog`.
A provider that needs something these fields can't say needs a small hook in
`signin.go` or `token.go`, named for what it does.
