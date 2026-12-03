# Post-quantum cryptography

This page states what Orchestrator does today against a future quantum computer, what it cannot
do yet, and how to check. Reference points: NIST FIPS 203 (ML-KEM), FIPS 204 (ML-DSA),
FIPS 205 (SLH-DSA) and the NSA CNSA 2.0 guidance.

Two threats matter. **Harvest now, decrypt later** (recorded traffic decrypted years from now) is
a key-exchange problem and is addressed today. **Forged signatures** need a quantum computer to
exist first and are a certificate problem; those parts still depend on the ecosystem.

## What is post-quantum safe

| Area | Primitive | Status |
|---|---|---|
| Dashboard HTTPS (port 8443) and agent links, key exchange | TLS 1.3 with hybrid X25519MLKEM768 (ML-KEM-768 + X25519), Go default | Safe against harvest-now-decrypt-later, when the peer supports it (current Chrome, Firefox, Safari, Go, cloudflared) |
| Minimum TLS version | TLS 1.3 on the dashboard listener | Enforced. `ORCH_TLS_MIN_VERSION=1.2` relaxes it for old clients |
| Secrets and env values at rest | AES-256-GCM, 256-bit key (`ORCH_SECRET_KEY` / `<db>.key`) | Safe (Grover leaves ~128-bit strength) |
| Password-protected backups | AES-256-GCM; key from the password with Argon2id (64 MiB, 3 passes) | Safe; strength is bounded by the password. Backups written before this change (PBKDF2-SHA256) still restore |
| User passwords | Argon2id (64 MiB, 3 passes). Older PBKDF2 hashes still verify | Safe; same caveat |
| Tokens, API keys, enrolment tokens | Random 256-bit-class secrets stored as SHA-256 | Safe (preimage resistance stays ~128-bit, and inputs are random, not guessable) |
| Update and image checksums | SHA-256 | Safe for integrity |

## What is not post-quantum yet

- **Certificates and signatures.** Dashboard certificates (uploaded, Let's Encrypt or DNS-challenge)
  are RSA or ECDSA, so a future quantum computer could forge them. No public CA issues
  post-quantum certificates yet, and Go's standard library has no ML-DSA/SLH-DSA, so Orchestrator
  does not pretend otherwise.
- **Command signing and server identity** use Ed25519 (`internal/api/sign.go`, `discover.go`).
  They protect against a network attacker today; a quantum attacker could forge them. Moving
  to ML-DSA is possible once it ships in the Go standard library, and needs a signature-format
  version bump so old agents keep working.
- **SSO, GitHub, Cloudflare and S3.** Those providers choose their own TLS settings and signing.
  Our outbound clients offer the hybrid group, but the provider has to accept it. S3 SigV4 uses
  HMAC-SHA256 (fine); the provider decides the rest.
- **Hash width.** Secrets are hashed with SHA-256, not SHA-384 as CNSA 2.0 asks for. This is
  acceptable for random high-entropy inputs; it would not be for human-chosen ones, which is why
  passwords use Argon2id.

## How to verify

- **Tests:** `go test ./internal/server -run TLS` completes a handshake with a client offering only
  `X25519MLKEM768` and fails if the dashboard stops negotiating it or accepts TLS 1.2.
- **Live:** `openssl s_client -connect host:8443 -tls1_3 -groups X25519MLKEM768` (OpenSSL 3.5+)
  should report `Negotiated TLS1.3 group: X25519MLKEM768`. In Chrome, the padlock details show
  `X25519MLKEM768` as the key exchange.
- **Backups:** `head -c 8 backup.enc` prints `ORCHBK02` for new files (`ORCHBK01` is the legacy format).

## Notes for developers

Do not set `tls.Config.CurvePreferences` anywhere: Go's default list is what includes the hybrid
group, and setting the field removes it. Build with a Go release that has ML-KEM in TLS by default
(1.24+; this repository uses 1.26).
