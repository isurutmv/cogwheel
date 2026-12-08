# Password hashing

```go
h, err := hash.Make(password)   // store h
ok := hash.Check(password, h)
if ok && hash.NeedsRehash(h) {  // the algorithm or cost changed since h was made
	h, _ = hash.Make(password)
}
```

The auth package does this for you at login.

## Algorithms

| Driver | Format | Where |
|---|---|---|
| `pbkdf2` (default) | `$pbkdf2-sha256$i=600000$salt$hash` | the framework (standard library) |
| `argon2id` | `$argon2id$v=19$m=65536,t=3,p=2$salt$hash` | `github.com/isurutmv/cogwheel/hash/xcrypto` |
| `bcrypt` | `$2y$12$...` (also `$2a$`, `$2b$`) | `github.com/isurutmv/cogwheel/hash/xcrypto` |

PBKDF2-HMAC-SHA256 with 600,000 iterations is OWASP's recommendation for PBKDF2
and the algorithm Django uses by default. argon2id resists GPU cracking better;
bcrypt is what Laravel uses. Those two need `golang.org/x/crypto`, so they live in
a separate module and the framework keeps no third-party dependencies:

```bash
go get github.com/isurutmv/cogwheel/hash/xcrypto
```

```go
// in a provider's Register
hash.Extend("argon2id", xcrypto.Argon2id(xcrypto.Argon2Params{}))
hash.Extend("bcrypt", xcrypto.Bcrypt(12))
```

Then set `HASH_DRIVER=argon2id`. The formats match PHP's `password_hash`, so
passwords imported from a Laravel application verify as they are.

## Changing algorithms

`Check` recognizes every registered format, whichever driver is configured. After
you switch drivers or raise the cost, old hashes still verify, `NeedsRehash`
reports them, and they are replaced at each user's next login. Nobody has to
reset their password.

## Configuration

`config/hashing.go` reads `HASH_DRIVER` (default `pbkdf2`) and
`HASH_PBKDF2_ITERATIONS`. Lower the iterations only for tests, where hashing at
full cost slows things down (factories already reuse one hash).

A custom driver implements `hash.Driver` (`Hash`, `Verify`, `NeedsRehash`,
`Identifies`) and is registered with `hash.Extend`.
