# Grain File Format (v1)

This document specifies the byte format used by `AESFileEncryptor`
(`EncryptStream`, `EncryptFile`, and their `*WithAAD` variants). It is the
reference for interoperability; `testdata/fileformat_kat.json` contains
known-answer vectors produced by an independent implementation
(`testdata/gen_kat.py`, Python `cryptography`).

All multi-byte integers are big-endian (network order).

## 1. Constants

| Name | Value | Notes |
| --- | --- | --- |
| magic | `47 52 4E 43` (`"GRNC"`) | ASCII "GRNC" |
| version | `0x01` | Any other value is rejected |
| chunk size | 65536 bytes | plaintext bytes per frame |
| AEAD | AES-GCM | 16-byte tag, 12-byte nonce |
| key ID size | 16 bytes | |
| salt size | 16 bytes | |
| base nonce size | 12 bytes | |
| header size | 50 bytes | |
| HKDF info | `"grain-file-encryption-v1"` | |
| key ID info | `"grain-file-key-id-v1"` | |
| max frame payload | 65536 + 16 bytes | ciphertext + tag |

## 2. Header

The stream starts with a 50-byte header. It is written once per stream and is
bound into every chunk's AEAD associated data.

| Offset | Size | Field | Value |
| --- | --- | --- | --- |
| 0 | 4 | magic | `"GRNC"` |
| 4 | 1 | version | `0x01` |
| 5 | 1 | flags | `0x00`; decryption rejects any non-zero value |
| 6 | 16 | key ID | key-identification tag (see §3) |
| 22 | 16 | HKDF salt | random per stream |
| 38 | 12 | base nonce | random per stream |

`flags` is reserved: readers must reject non-zero values, so a future feature
that needs new semantics must bump `version` instead.

### Key ID

The key ID is a public routing tag derived from the master key:

```
keyID = SHA-256("grain-file-key-id-v1" || 0x00 || masterKey)[0:16]
```

`NewAESFileEncryptor` initializes the key ID to this derived value. An
application that separates key selection from key material may override it
with `SetKeyID` (any 16 bytes, or empty to restore the derived value), for
example a KMS key-version identifier. Decryption uses `SetExpectedKeyID` to
install the ID it requires; a mismatch is rejected with `ErrKeyIDMismatch`
before any HKDF/AEAD work. The key ID is not secret and does not weaken the
key.

## 3. Key derivation

```
subkey = HKDF-SHA256(ikm = masterKey, salt = header[22:38],
                     info = "grain-file-encryption-v1", length = 32)
```

The AEAD is AES-256-GCM. The derived subkey is wiped as soon as the AEAD is
initialized (`crypto/aes` intentionally keeps its own expanded key schedule).

## 4. Chunking and AEAD input

Let `chunkIndex` be a 64-bit counter starting at 0, incremented once per frame.

- **Plaintext chunk**: 0..65536 bytes. Every frame except the last must hold
  exactly 65536 plaintext bytes; the last frame may hold 0..65536 bytes
  (an empty plaintext is one final frame with 0 bytes).
- **Nonce**: 12-byte copy of `baseNonce` with `chunkIndex` XORed into the last
  8 bytes. Equivalently, interpret `baseNonce[4:12]` as a big-endian `uint64`
  and XOR `chunkIndex` into it.
- **Associated data** (`AAD`), the concatenation of:

| Part | Size | Value |
| --- | --- | --- |
| header prefix | 50 | the full header bytes |
| context AAD | 0..N | caller context from the `*WithAAD` API, otherwise empty |
| chunk index | 8 | `chunkIndex` big-endian |
| isLast | 1 | `0x00` for non-final, `0x01` for final |

- **Ciphertext**: `AES-GCM.Seal(subkey, nonce, plaintext, AAD)`, i.e.
  plaintext bytes followed by the 16-byte tag.

Binding the header (including salt, nonce, key ID, version, flags) into every
chunk's AAD makes header tampering fail authentication, and also binds the
context and the position/last-ness of each chunk.

## 5. Frame layout

Each frame is:

| Offset in frame | Size | Field | Value |
| --- | --- | --- | --- |
| 0 | 1 | isLast | `0x00` or `0x01` |
| 1 | 4 | chunkLen | ciphertext length = plaintext length + 16 |
| 5 | chunkLen | ciphertext | AEAD output (contains the tag) |

Rules:

- `isLast` must be 0 or 1; anything else is rejected.
- For every frame except the last: `chunkLen` must be exactly
  `65536 + 16 = 65552`.
- For the last frame: `16 <= chunkLen <= 65552`.
- A well-formed stream ends immediately after the final frame; trailing bytes
  are rejected. A stream that ends before a final frame is rejected.

## 6. Decryption procedure

1. Read the 50-byte header. Reject a short read with `ErrInvalidCiphertext`.
2. Check magic (`ErrInvalidCiphertext` on mismatch), version (`ErrUnsupportedFormat`
   for anything other than `0x01`), flags (`ErrInvalidCiphertext` if non-zero).
3. If an expected key ID is configured, compare it with `header[6:22]` and
   return `ErrKeyIDMismatch` on mismatch.
4. Require a non-empty master key (`ErrInvalidKey`), derive the subkey (§3).
5. For each frame: read the 5-byte frame header, validate `isLast` and
   `chunkLen` (§5), then read exactly `chunkLen` bytes with `io.ReadFull`.
   Short payloads are `ErrInvalidCiphertext`.
6. Decrypt with the chunk nonce and AAD (§4). Any authentication failure is
   `ErrInvalidCiphertext`.
7. On the final frame, verify that the source is exhausted; otherwise return
   `ErrInvalidCiphertext` ("trailing data after final authenticated chunk").
   Exiting the loop without a final frame is `ErrInvalidCiphertext`
   ("stream ended prematurely").

No plaintext from a tampered stream is returned as authenticated data: a
mid-stream authentication failure returns an error, and callers must discard
any plaintext already written (the file helpers write to a temporary file and
never rename it on failure).

## 7. Errors

| Condition | Error |
| --- | --- |
| Bad magic, flags, frame fields, truncation, tag failure | `ErrInvalidCiphertext` |
| Unknown version byte | `ErrUnsupportedFormat` |
| Expected key ID set and different from header | `ErrKeyIDMismatch` |
| Empty master key | `ErrInvalidKey` |
| Non-16-byte explicit key ID | `ErrInvalidParameter` |

## 8. Known-answer vectors

`testdata/gen_kat.py` independently computes HKDF-SHA256, AES-GCM, the header,
and the framing with Python `cryptography`, and writes
`testdata/fileformat_kat.json`:

| Vector | Plaintext | Context | Frames |
| --- | --- | --- | --- |
| `empty-nil-aad` | 0 bytes | empty | 1 final, 16-byte payload |
| `short-nil-aad` | `hello, grain file format!` (25 bytes) | empty | 1 final, 41-byte payload |
| `multi-chunk-context-aad` | 65546 bytes (`a-z` repeated) | `vector-3-context` | 65552-byte non-final + 26-byte final |
| `two-full-chunks` | 131072 bytes (`a-z` repeated) | empty | two full 64 KiB frames, no empty trailer |
| `full-final-chunk` | 65536 bytes | `full-final` | 1 final full 64 KiB frame |
| `key-id-override` | 15 bytes | empty | 1 final; header key ID set explicitly |
| `aes-128-master-key` | 18 bytes | empty | 1 final; 16-byte master key |
| `aes-192-master-key` | 18 bytes | empty | 1 final; 24-byte master key |

Only the derived key-ID vectors assert `DeriveKeyID` consistency
(`key_id_overridden`); the override vector pins explicit key-ID header bytes.
`TestFileFormatKnownAnswersRejectsTampering` additionally flips/truncates every
header field and frame component of the `short-nil-aad` stream and asserts the
documented sentinel (`ErrInvalidCiphertext`, `ErrUnsupportedFormat`,
`ErrKeyIDMismatch`).

Each vector records the master key, key ID, salt, base nonce, context AAD,
plaintext, per-chunk plaintext lengths, and the complete stream bytes.

Regenerate and verify:

```bash
python3 testdata/gen_kat.py          # requires `pip install cryptography`
go test -run TestFileFormatKnownAnswers
```

`TestFileFormatKnownAnswers` checks the constants, `DeriveKeyID`, the full
encrypted stream byte-for-byte, decryption round-trip, rejection of a wrong
context, and the frame boundaries. Any format change must update this document,
the generator, and the JSON in the same commit.
