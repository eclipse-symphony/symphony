# JWT handler

JWT handler retrieves and verifies a [JWT token](https://jwt.io/) from an authorization header in the request and allows the request to be handled only when the token can be verified.

JWT handler is plugged into an [HTTP binding](../bindings/http-binding.md) via the binding’s [pipeline](../bindings/http-binding.md#pipeline) configuration, for example:

```json
"pipeline": [
  {
    "type": "middleware.http.jwt",                   
    "properties": {
      "ignorePaths": ["/v1alpha2/users/auth"],
      "verifyKey": "$env:SYMPHONY_JWT_SIGNING_KEY"
    }
  }
]
```

The `/v1alpha2/solutionversion/instances` endpoint requires authentication and must not be included in `ignorePaths`. HTTP proxy callers must authenticate when calling this endpoint on a JWT-protected listener.

## Handler configuration

|Property|Value|
|--------|--------|
| `authHeader` | Authorization header name. Default is `Authorization`. |
| `ignorePath` | Paths to be excluded from authorization, as a string array. |
| `verifyKey` | Token verification key<sup>1</sup>. |
| `mustHave` | Required claims in the token. Values are not checked, as a string array. To check claim values, use `mustHave`. |
| `mustMatch` | Required claims with specified values<sup>2</sup>. |

<sup>1</sup> Verification key can be a shared secret or a public key (starts with `-----BEGIN PUBLIC KEY-----`). Use the `$env:<VARIABLE>` syntax to read the key from an environment variable; Symphony refuses to start if the variable is empty. Symphony configurations read the shared secret from `SYMPHONY_JWT_SIGNING_KEY`, which is also used by the users vendor to sign tokens. Never put a real key directly in a configuration file.

<sup>2</sup> Sample `mustMatch` config:

  ```json
  "mustMatch": {
    "subject": "some-subject",
    "foo": "bar",
    "iat": 1516239022.0
  }
  ```
