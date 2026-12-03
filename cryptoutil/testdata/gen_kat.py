#!/usr/bin/env python3
"""Independent known-answer vector generator for the Grain file format (v1).

This script intentionally uses only Python's `cryptography` package (not the Go
implementation) so that the generated stream bytes are an external reference:
the Go KAT test must match these bytes even if the Go code has a bug.

Run from the cryptoutil directory:  python3 testdata/gen_kat.py
Requires: cryptography >= 41
"""
import base64
import hashlib
import json
import os

from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

MAGIC = b"GRNC"
VERSION = 0x01
SALT_LEN = 16
NONCE_LEN = 12
KEY_ID_LEN = 16
CHUNK = 64 * 1024
OVERHEAD = 16
INFO = b"grain-file-encryption-v1"
KEY_ID_INFO = b"grain-file-key-id-v1"


def derive_key_id(master: bytes) -> bytes:
    return hashlib.sha256(KEY_ID_INFO + b"\x00" + master).digest()[:KEY_ID_LEN]


def derive_file_key(master: bytes, salt: bytes) -> bytes:
    return HKDF(
        algorithm=hashes.SHA256(),
        length=32,
        salt=salt,
        info=INFO,
    ).derive(master)


def chunk_nonce(base_nonce: bytes, index: int) -> bytes:
    prefix = base_nonce[:4]
    tail = int.from_bytes(base_nonce[4:], "big") ^ index
    return prefix + tail.to_bytes(8, "big")


def chunk_plaintext(plaintext: bytes) -> list[bytes]:
    if len(plaintext) == 0:
        return [b""]
    # The Go encoder emits fixed 64 KiB chunks and uses the last read as the
    # final frame, so an exact multiple of CHUNK ends with a full final chunk
    # (there is no trailing empty frame).
    return [plaintext[i:i + CHUNK] for i in range(0, len(plaintext), CHUNK)]


def encrypt(master: bytes, salt: bytes, base_nonce: bytes, plaintext: bytes,
            context_aad: bytes, key_id: bytes) -> bytes:
    key = derive_file_key(master, salt)
    header = MAGIC + bytes([VERSION, 0]) + key_id + salt + base_nonce
    assert len(header) == 50
    aead = AESGCM(key)

    chunks = chunk_plaintext(plaintext)
    out = bytearray(header)
    for i, chunk in enumerate(chunks):
        is_last = 1 if i == len(chunks) - 1 else 0
        aad = header + context_aad + i.to_bytes(8, "big") + bytes([is_last])
        ct = aead.encrypt(chunk_nonce(base_nonce, i), chunk, aad)
        out += bytes([is_last]) + len(ct).to_bytes(4, "big") + ct
    return bytes(out)


def vector(name, master, salt, nonce, plaintext, context_aad, key_id=None):
    actual_key_id = key_id if key_id is not None else derive_key_id(master)
    stream = encrypt(master, salt, nonce, plaintext, context_aad, actual_key_id)
    boundaries = chunk_plaintext(plaintext)
    return {
        "name": name,
        "master_key_hex": master.hex(),
        "key_id_hex": actual_key_id.hex(),
        "key_id_overridden": key_id is not None,
        "salt_hex": salt.hex(),
        "base_nonce_hex": nonce.hex(),
        "context_aad_hex": context_aad.hex(),
        "plaintext_b64": base64.b64encode(plaintext).decode(),
        "chunk_lengths": [len(c) for c in boundaries],
        "stream_b64": base64.b64encode(stream).decode(),
    }


def main():
    key_a = bytes.fromhex("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
    salt_a = bytes.fromhex("a0a1a2a3a4a5a6a7a8a9aaabacadaeaf")
    nonce_a = bytes.fromhex("b0b1b2b3b4b5b6b7b8b9babbbcbdbebf")[:12]

    key_b = bytes.fromhex("1f1e1d1c1b1a191817161514131211100f0e0d0c0b0a09080706050403020100")
    salt_b = bytes.fromhex("0123456789abcdef0123456789abcdef")
    nonce_b = bytes.fromhex("f0e0d0c0b0a090807060504030201000")[:12]

    key_128 = bytes.fromhex("00112233445566778899aabbccddeeff")
    key_192 = bytes.fromhex("000102030405060708090a0b0c0d0e0f1011121314151617")
    salt_c = bytes.fromhex("ffeeddccbbaa99887766554433221100")
    nonce_c = bytes.fromhex("0f0e0d0c0b0a09080706050403020100")[:12]

    pattern = bytes((i * 7 + 3) % 256 for i in range(CHUNK + 10))
    two_full = bytes((i * 13 + 1) % 256 for i in range(2 * CHUNK))
    full_final = bytes((i * 31 + 9) % 256 for i in range(CHUNK))

    vectors = [
        vector("empty-nil-aad", key_a, salt_a, nonce_a, b"", b""),
        vector("short-nil-aad", key_a, salt_a, nonce_a, b"hello, grain file format!", b""),
        vector("multi-chunk-context-aad", key_b, salt_b, nonce_b, pattern, b"vector-3-context"),
        vector("two-full-chunks", key_a, salt_a, nonce_a, two_full, b""),
        vector("full-final-chunk", key_a, salt_a, nonce_a, full_final, b"full-final"),
        vector("key-id-override", key_a, salt_a, nonce_a, b"kms routing tag", b"",
               key_id=b"kms-version-0001"),
        vector("aes-128-master-key", key_128, salt_c, nonce_c, b"aes-128 master key", b""),
        vector("aes-192-master-key", key_192, salt_c, nonce_c, b"aes-192 master key", b""),
    ]

    doc = {
        "format": "grain-file-v1",
        "magic": MAGIC.decode(),
        "version": VERSION,
        "chunk_size": CHUNK,
        "aead_overhead": OVERHEAD,
        "hkdf_info": INFO.decode(),
        "vectors": vectors,
    }
    path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "fileformat_kat.json")
    with open(path, "w", encoding="utf-8") as f:
        json.dump(doc, f, indent=1)
        f.write("\n")
    print("wrote", path, "with", len(vectors), "vectors")


if __name__ == "__main__":
    main()
