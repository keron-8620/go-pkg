package cryptoutil

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const (
	// FileChunkSize defines the plaintext chunk size (64 KiB) for streaming file encryption.
	FileChunkSize = 64 * 1024
	// FileMagic represents the 4-byte header identifier for Grain encrypted files.
	FileMagic = "GRNC"
	// FileVersion is the only supported on-disk format version byte. The file format is
	// versioned explicitly so future revisions can reject or migrate unknown layouts.
	FileVersion byte = 0x01

	// FileSaltLen is the salt length (16 bytes / 128 bits) used for per-file HKDF key derivation.
	FileSaltLen = 16
	// FileBaseNonceLen is the base nonce length (12 bytes / 96 bits) used for stream chunk nonces.
	FileBaseNonceLen = 12
	// FileKeyIDLen is the fixed key-identifier length stored in every stream header.
	FileKeyIDLen = 16

	// FileHeaderSize is the total stream header length:
	// Magic (4B) | Version (1B) | Flags (1B) | KeyID (16B) | HKDF salt (16B) | Base nonce (12B).
	FileHeaderSize = 4 + 1 + 1 + FileKeyIDLen + FileSaltLen + FileBaseNonceLen

	// fileEncryptionInfo is the HKDF info string used to derive the per-file subkey.
	fileEncryptionInfo = "grain-file-encryption-v1"
	// fileKeyIDInfo domain-separates key identifiers from other uses of the same key material.
	fileKeyIDInfo = "grain-file-key-id-v1"

	fileHeaderFlagsOffset = 5
	fileHeaderKeyIDOffset = 6
	fileHeaderSaltOffset  = fileHeaderKeyIDOffset + FileKeyIDLen
	fileHeaderNonceOffset = fileHeaderSaltOffset + FileSaltLen

	// maxFileChunksPerStream bounds the number of chunks a single stream may contain.
	// Each stream derives a fresh 256-bit file key, and AES-GCM with 96-bit nonces must
	// not encrypt more than 2^32 messages under one key (NIST SP 800-38D). At 64 KiB per
	// chunk that is 2^48 bytes (256 TiB) per file.
	maxFileChunksPerStream uint64 = 1 << 32
)

// StreamEncryptor defines streaming encryption across io.Reader and io.Writer.
type StreamEncryptor interface {
	EncryptStream(ctx context.Context, src io.Reader, dst io.Writer) error

	// DecryptStream reads and verifies an authenticated encrypted stream from src and writes plaintext to dst.
	//
	// Security & Partial Data Flush Notice:
	// DecryptStream verifies and writes plaintext incrementally chunk-by-chunk (64 KiB per block).
	// If the stream is truncated, tampered with midway, or aborted via context cancellation, all chunks
	// verified up to that point WILL remain written in dst. Callers writing to non-rollback destinations
	// (such as external network sockets or existing files) must be prepared to handle partial plaintext
	// or use a transactional wrapper. For file operations, always prefer AESFileEncryptor.DecryptFile,
	// which guarantees atomic rollback on any failure.
	DecryptStream(ctx context.Context, src io.Reader, dst io.Writer) error
}

// FileEncryptor defines file-level encryption and decryption.
type FileEncryptor interface {
	EncryptFile(ctx context.Context, srcPath, dstPath string) error
	DecryptFile(ctx context.Context, srcPath, dstPath string) error
}

// AESFileEncryptor implements authenticated streaming encryption for files using AES-GCM chunking.
//
// Every stream gets a fresh 16-byte salt, derives an isolated 256-bit file key via HKDF-SHA256 from the
// master key, and authenticates the complete 50-byte stream header (magic, version, flags, key ID, salt,
// base nonce) as the AAD prefix of every chunk. That authenticates the header against substitution and
// downgrade, and binds each chunk to its position (big-endian chunk index) and to the final-chunk flag.
// Chunks are additionally bound to optional caller-supplied associated data via EncryptStreamWithAAD /
// EncryptFileWithAAD.
//
// Key IDs & Rotation:
// A stream header carries a fixed 16-byte key identifier. Use SetKeyID to write one (for example
// DeriveKeyID(masterKey)) and SetExpectedKeyID to make decryption reject streams written under a
// different key or key version with ErrKeyIDMismatch. Key IDs are opaque equality tags, not secrets;
// they enable multi-key keyrings and staged rotation without trial decryption.
//
// Concurrency & Copying Notice:
// An AESFileEncryptor holds mutable state (master key, key IDs). It must not be copied after first use.
// SetKeyID, SetExpectedKeyID, and Zero synchronize with EncryptStream/DecryptStream through mu: Zero
// waits for in-flight streams to return before clearing key material. Streaming methods take RLock, so
// multiple streams may run concurrently on the same encryptor.
//
// AES-GCM Usage Limit:
// A fresh file key is derived for every stream, so a single stream must not exceed 2^32 chunks
// (256 TiB at 64 KiB per chunk); EncryptStream enforces that bound with ErrNonceExhausted before the
// limit can be crossed. The per-stream key also isolates files from one another; rotate the master
// key according to its own volume/retention policy.
type AESFileEncryptor struct {
	mu sync.RWMutex

	masterKey []byte

	// keyID is written into streams created by this encryptor. It defaults to DeriveKeyID(masterKey).
	keyID [FileKeyIDLen]byte

	// checkKeyID requires decrypted streams to carry expectedKeyID.
	checkKeyID    bool
	expectedKeyID [FileKeyIDLen]byte

	// chunkLimit bounds how many chunks one stream may encrypt or decrypt; zero
	// means maxFileChunksPerStream. It is unexported so tests can lower it to
	// exercise the bound without writing 256 TiB.
	chunkLimit uint64
}

// Compile-time checks that AESFileEncryptor satisfies the exported interfaces.
var (
	_ StreamEncryptor = (*AESFileEncryptor)(nil)
	_ FileEncryptor   = (*AESFileEncryptor)(nil)
)

// NewAESFileEncryptor creates an AESFileEncryptor from a raw AES key.
// key must be 16, 24, or 32 bytes; 32-byte keys (AES-256) are recommended.
// The key is copied, so the caller may wipe its buffer with ZeroBytes immediately.
func NewAESFileEncryptor(key []byte) (*AESFileEncryptor, error) {
	if err := ValidateKeySize(key, "aes"); err != nil {
		return nil, err
	}
	fe := &AESFileEncryptor{
		masterKey:  append([]byte(nil), key...),
		chunkLimit: maxFileChunksPerStream,
	}
	copy(fe.keyID[:], DeriveKeyID(fe.masterKey))
	return fe, nil
}

// DeriveKeyID returns a stable 16-byte key identifier for key material, suitable for SetKeyID and
// SetExpectedKeyID. It is the truncated SHA-256 of a domain-separated representation of keyMaterial,
// so equal keys yield equal IDs and the ID reveals no information about the key beyond that equality.
// The returned slice is always FileKeyIDLen bytes (all zero for empty input).
func DeriveKeyID(keyMaterial []byte) []byte {
	id := make([]byte, FileKeyIDLen)
	if len(keyMaterial) == 0 {
		return id
	}
	h := sha256.New()
	h.Write([]byte(fileKeyIDInfo))
	h.Write([]byte{0})
	h.Write(keyMaterial)
	sum := h.Sum(nil)
	return append(id[:0], sum[:FileKeyIDLen]...)
}

// SetKeyID configures the key identifier written into new streams. id must be empty (clear the key ID)
// or exactly FileKeyIDLen bytes. The identifier is stored in the header and authenticated, so it cannot
// be altered without failing chunk authentication.
func (fe *AESFileEncryptor) SetKeyID(id []byte) error {
	if len(id) != 0 && len(id) != FileKeyIDLen {
		return sentinelf(ErrInvalidParameter, "file key ID must be empty or %d bytes, got %d", FileKeyIDLen, len(id))
	}
	fe.mu.Lock()
	defer fe.mu.Unlock()
	fe.keyID = [FileKeyIDLen]byte{}
	if len(id) == 0 {
		if len(fe.masterKey) > 0 {
			copy(fe.keyID[:], DeriveKeyID(fe.masterKey))
		}
		return nil
	}
	copy(fe.keyID[:], id)
	return nil
}

// SetExpectedKeyID configures the key identifier that decryption requires. id must be empty (accept any
// key ID) or exactly FileKeyIDLen bytes. When set, DecryptStream/DecryptFile reject streams whose header
// key ID differs with ErrKeyIDMismatch, before deriving a file key.
func (fe *AESFileEncryptor) SetExpectedKeyID(id []byte) error {
	if len(id) != 0 && len(id) != FileKeyIDLen {
		return sentinelf(ErrInvalidParameter, "expected file key ID must be empty or %d bytes, got %d", FileKeyIDLen, len(id))
	}
	fe.mu.Lock()
	defer fe.mu.Unlock()
	fe.checkKeyID = len(id) != 0
	fe.expectedKeyID = [FileKeyIDLen]byte{}
	copy(fe.expectedKeyID[:], id)
	return nil
}

// KeyID returns a copy of the key identifier written into new streams (all zero when unset).
func (fe *AESFileEncryptor) KeyID() []byte {
	fe.mu.RLock()
	defer fe.mu.RUnlock()
	return append([]byte(nil), fe.keyID[:]...)
}

// Zero sanitizes the stored master key and makes the encryptor unusable for encryption and decryption.
// Zero waits for all in-flight EncryptStream/DecryptStream calls to complete. Configured key IDs are
// retained: they are public routing tags, not key material.
//
// Wiping is best-effort: it clears the []byte buffers this value owns, but cannot reach AES key
// schedules already expanded inside cipher.AEAD, intermediate copies made by callers, or immutable
// strings. Keep secrets in []byte and wipe them as soon as the operation completes.
func (fe *AESFileEncryptor) Zero() {
	fe.mu.Lock()
	defer fe.mu.Unlock()

	if fe.masterKey != nil {
		ZeroBytes(fe.masterKey)
		fe.masterKey = nil
	}
}

// computeChunkNonceInto populates dst (minimum 12 bytes) with the derived nonce for chunkIndex.
func computeChunkNonceInto(dst, baseNonce []byte, chunkIndex uint64) {
	copy(dst[:12], baseNonce[:12])
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], chunkIndex)
	for i := 0; i < 8; i++ {
		dst[4+i] ^= counter[i]
	}
}

// computeChunkAADInto populates dst (minimum len(headerPrefix)+len(contextAAD)+9 bytes) with the STREAM
// AAD: the authenticated stream header, caller-supplied contextAAD (may be nil), the big-endian chunk
// index, and the final-chunk flag. Binding the header prevents version, key ID, salt, or base-nonce
// substitution; the optional context binds the stream to application data.
func computeChunkAADInto(dst, headerPrefix, contextAAD []byte, chunkIndex uint64, isLast byte) {
	n := copy(dst, headerPrefix)
	n += copy(dst[n:], contextAAD)
	binary.BigEndian.PutUint64(dst[n:n+8], chunkIndex)
	dst[n+8] = isLast
}

// writeFull writes p unless the writer accepts fewer than len(p) bytes, in which case it reports
// io.ErrShortWrite. io.Writer implementations are allowed to return a short count with a nil error;
// every framing write must treat that as a failure or the stream would be silently truncated.
func writeFull(w io.Writer, p []byte) error {
	n, err := w.Write(p)
	if err != nil {
		return err
	}
	if n != len(p) {
		return io.ErrShortWrite
	}
	return nil
}

// EncryptStream streams and encrypts data from src to dst in authenticated 64 KiB chunks.
// It generates a fresh salt and base nonce, derives an ephemeral 256-bit file key via HKDF-SHA256, and
// authenticates the stream header together with every chunk. It uses pre-allocated buffers inside the
// stream context to achieve zero per-chunk heap allocations.
//
// On a mid-stream error dst may already contain a partial authenticated prefix of the
// stream; the final frame and terminator are never emitted. Callers writing to a file
// should discard the output on error, or use EncryptFile, which installs atomically.
//
// If the input would exceed the encryptor's chunk limit, encryption fails with
// ErrNonceExhausted; the decryption-side limit reports the same condition as
// ErrTooManyChunks. Split the input across multiple files in that case.
func (fe *AESFileEncryptor) EncryptStream(ctx context.Context, src io.Reader, dst io.Writer) error {
	return fe.EncryptStreamWithAAD(ctx, src, dst, nil)
}

// EncryptStreamWithAAD is EncryptStream with caller-supplied associated data. contextAAD is authenticated
// as part of every chunk's AAD but is not stored in the stream: the same bytes must be supplied to
// DecryptStreamWithAAD. Bind a stream to application context (destination path, file ID, record version)
// so that whole-file substitution and rollback under one shared master key fail authentication. Pass nil
// to produce a stream identical to EncryptStream (the zero per-chunk allocation fast path).
func (fe *AESFileEncryptor) EncryptStreamWithAAD(ctx context.Context, src io.Reader, dst io.Writer, contextAAD []byte) error {
	if src == nil {
		return sentinelf(ErrInvalidParameter, "src must not be nil")
	}
	if dst == nil {
		return sentinelf(ErrInvalidParameter, "dst must not be nil")
	}
	return fe.encryptStream(ctx, src, dst, contextAAD, rand.Reader)
}

// encryptStream implements EncryptStreamWithAAD with an injectable random source, which is used by the
// known-answer tests to produce deterministic headers. Production callers always pass crypto/rand.Reader.
func (fe *AESFileEncryptor) encryptStream(ctx context.Context, src io.Reader, dst io.Writer, contextAAD []byte, random io.Reader) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	fe.mu.RLock()
	defer fe.mu.RUnlock()

	if len(fe.masterKey) == 0 {
		return sentinelf(ErrInvalidKey, "file encryption requires a master key (encryptor has been zeroed)")
	}

	salt := make([]byte, FileSaltLen)
	if _, err := io.ReadFull(random, salt); err != nil {
		return wrapIf(err, "failed to generate HKDF salt")
	}
	baseNonce := make([]byte, FileBaseNonceLen)
	if _, err := io.ReadFull(random, baseNonce); err != nil {
		return wrapIf(err, "failed to generate base nonce")
	}

	fileKey, err := HKDFSHA256(fe.masterKey, salt, []byte(fileEncryptionInfo), 32)
	if err != nil {
		return wrapIf(err, "failed to derive file subkey via HKDF")
	}
	block, err := aes.NewCipher(fileKey)
	ZeroBytes(fileKey) // Zero derived fileKey immediately after initializing the block cipher
	if err != nil {
		return wrapIf(err, "failed to create AES cipher from derived file key")
	}
	activeAEAD, err := cipher.NewGCM(block)
	if err != nil {
		return wrapIf(err, "failed to create GCM AEAD from derived file key")
	}

	header := make([]byte, FileHeaderSize)
	copy(header[:4], FileMagic)
	header[4] = FileVersion
	// header[fileHeaderFlagsOffset] stays zero (reserved flags).
	copy(header[fileHeaderKeyIDOffset:fileHeaderSaltOffset], fe.keyID[:])
	copy(header[fileHeaderSaltOffset:fileHeaderNonceOffset], salt)
	copy(header[fileHeaderNonceOffset:], baseNonce)

	if err := writeFull(dst, header); err != nil {
		return wrapIf(err, "failed to write stream header")
	}

	bufA := make([]byte, FileChunkSize)
	bufB := make([]byte, FileChunkSize)
	// The encryption buffers briefly hold plaintext; wipe them when the stream ends (success or error).
	defer ZeroBytes(bufA)
	defer ZeroBytes(bufB)

	nA, errA := io.ReadFull(src, bufA)
	if errA != nil && errA != io.EOF && errA != io.ErrUnexpectedEOF {
		return wrapIf(errA, "failed to read source stream")
	}

	// The header is the AAD prefix of every chunk; contextAAD, when supplied, follows it.
	aadLen := FileHeaderSize + 9 + len(contextAAD)

	// Reusable stack buffers to avoid per-chunk heap allocations. The stack AAD buffer covers the
	// nil-context fast path; caller-provided AAD needs a heap slice sized for its own length.
	var (
		nonceBuf       [12]byte
		aadBuf         [FileHeaderSize + 9]byte
		frameHeaderBuf [5]byte
	)
	nonce := nonceBuf[:]
	var aad []byte
	if len(contextAAD) == 0 {
		aad = aadBuf[:aadLen]
	} else {
		aad = make([]byte, aadLen)
	}
	frameHeader := frameHeaderBuf[:]
	encBuf := make([]byte, 0, FileChunkSize+activeAEAD.Overhead())

	var chunkIndex uint64
	limit := fe.chunkLimit
	if limit == 0 {
		limit = maxFileChunksPerStream
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if chunkIndex >= limit {
			return sentinelf(ErrNonceExhausted, "file stream would exceed the %d-chunk AES-GCM limit; split the input across multiple files", limit)
		}

		nB, errB := io.ReadFull(src, bufB)
		if errB != nil && errB != io.EOF && errB != io.ErrUnexpectedEOF {
			return wrapIf(errB, "failed to read source stream")
		}

		isLast := byte(0x00)
		if nB == 0 {
			isLast = 0x01
		}

		computeChunkNonceInto(nonce, baseNonce, chunkIndex)
		computeChunkAADInto(aad, header, contextAAD, chunkIndex, isLast)

		// #nosec G407 -- nonce derived from random baseNonce + chunkIndex counter, unique per chunk
		encryptedChunk := activeAEAD.Seal(encBuf[:0], nonce, bufA[:nA], aad)

		// Framing: isLast (1B) + chunkLen (4B) + encrypted payload
		frameHeader[0] = isLast

		l := len(encryptedChunk)
		if l > FileChunkSize+activeAEAD.Overhead() {
			return sentinelf(ErrInvalidParameter, "encrypted chunk too large: %d bytes", l)
		}
		// #nosec G115 -- l is bounded by FileChunkSize+AEAD overhead (checked above).
		binary.BigEndian.PutUint32(frameHeader[1:], uint32(l))

		if err := writeFull(dst, frameHeader); err != nil {
			return wrapIf(err, "failed to write frame header")
		}
		if err := writeFull(dst, encryptedChunk); err != nil {
			return wrapIf(err, "failed to write encrypted frame")
		}

		if isLast == 0x01 {
			break
		}

		chunkIndex++
		nA = nB
		// Swap the buffers instead of copying: bufB holds the chunk just read and
		// becomes the plaintext buffer for the next frame, while the old bufA is
		// reused as the read buffer. Both backing arrays are still wiped by the
		// deferred ZeroBytes calls above.
		bufA, bufB = bufB, bufA
	}

	return nil
}

// DecryptStream reads and verifies an authenticated encrypted stream from src and writes plaintext to dst.
//
// Strict Stream Termination:
// A well-formed stream ends immediately after the final authenticated chunk. DecryptStream requires src
// to report io.EOF at that point and returns an error if any trailing bytes remain. Callers streaming over
// long-lived connections must ensure the reader signals EOF after the final chunk (e.g. by framing the
// ciphertext or closing the connection). Frame headers are validated before authentication: isLast must be
// 0 or 1, and every non-final chunk must carry exactly FileChunkSize bytes of plaintext (FileChunkSize plus
// the AEAD overhead on the wire).
//
// A stream may contain at most chunkLimit chunks (2^32 by default). Longer streams are rejected
// with ErrTooManyChunks before the excess chunks are authenticated or written.
//
// Security & Partial Data Flush Notice:
// DecryptStream operates incrementally: as each 64 KiB block passes AEAD authentication, it is immediately
// written to dst. If decryption encounters an authentication failure, corrupted chunk, mid-stream truncation,
// trailing data, or context cancellation, previously authenticated chunks remain written in dst. Callers writing to non-rollback
// destinations should buffer plaintext or ensure transactional guarantees.
// Context cancellation is only observed between chunks: a blocked src.Read or dst.Write is not interrupted.
// For files, DecryptFile is strongly recommended as it writes to an atomic temporary file and cleans up on failure.
func (fe *AESFileEncryptor) DecryptStream(ctx context.Context, src io.Reader, dst io.Writer) error {
	return fe.DecryptStreamWithAAD(ctx, src, dst, nil)
}

// DecryptStreamWithAAD is DecryptStream with caller-supplied associated data. contextAAD must be exactly
// the bytes supplied to EncryptStreamWithAAD: it is not stored in the stream, and a mismatch fails
// authentication on the first chunk. Pass nil for streams produced by EncryptStream.
func (fe *AESFileEncryptor) DecryptStreamWithAAD(ctx context.Context, src io.Reader, dst io.Writer, contextAAD []byte) error {
	if src == nil {
		return sentinelf(ErrInvalidParameter, "src must not be nil")
	}
	if dst == nil {
		return sentinelf(ErrInvalidParameter, "dst must not be nil")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	fe.mu.RLock()
	defer fe.mu.RUnlock()

	header := make([]byte, FileHeaderSize)
	if _, err := io.ReadFull(src, header); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return sentinelf(ErrInvalidCiphertext, "failed to read stream header: truncated ciphertext")
		}
		return wrapIf(err, "failed to read stream header")
	}

	if string(header[:4]) != FileMagic {
		return sentinelf(ErrInvalidCiphertext, "invalid file header: not a valid encrypted file")
	}
	if header[4] != FileVersion {
		return sentinelf(ErrUnsupportedFormat, "unsupported file version: %d", header[4])
	}
	if header[fileHeaderFlagsOffset] != 0 {
		return sentinelf(ErrInvalidCiphertext, "unsupported header flags: 0x%02x", header[fileHeaderFlagsOffset])
	}

	keyID := header[fileHeaderKeyIDOffset:fileHeaderSaltOffset]
	if fe.checkKeyID && !bytes.Equal(keyID, fe.expectedKeyID[:]) {
		return sentinelf(ErrKeyIDMismatch, "stream key ID %x does not match expected key ID %x", keyID, fe.expectedKeyID[:])
	}

	if len(fe.masterKey) == 0 {
		return sentinelf(ErrInvalidKey, "file decryption requires a master key (decryptor has been zeroed)")
	}

	salt := header[fileHeaderSaltOffset:fileHeaderNonceOffset]
	baseNonce := header[fileHeaderNonceOffset:]

	fileKey, err := HKDFSHA256(fe.masterKey, salt, []byte(fileEncryptionInfo), 32)
	if err != nil {
		return wrapIf(err, "failed to derive file subkey via HKDF")
	}
	block, err := aes.NewCipher(fileKey)
	ZeroBytes(fileKey) // Zero immediately after cipher creation
	if err != nil {
		return wrapIf(err, "failed to create AES cipher from derived file key")
	}
	activeAEAD, err := cipher.NewGCM(block)
	if err != nil {
		return wrapIf(err, "failed to create GCM AEAD from derived file key")
	}

	aadLen := FileHeaderSize + 9 + len(contextAAD)

	// Reusable stack buffers for the nil-context fast path; caller-provided AAD needs a heap slice.
	var (
		nonceBuf       [12]byte
		aadBuf         [FileHeaderSize + 9]byte
		frameHeaderBuf [5]byte
	)
	nonce := nonceBuf[:]
	var aad []byte
	if len(contextAAD) == 0 {
		aad = aadBuf[:aadLen]
	} else {
		aad = make([]byte, aadLen)
	}
	frameHeader := frameHeaderBuf[:]

	maxEncChunkLen := FileChunkSize + activeAEAD.Overhead()
	encBuf := make([]byte, maxEncChunkLen)
	plainBuf := make([]byte, 0, FileChunkSize)
	// Wipe the reusable plaintext buffer when leaving, so decrypted data does not linger in heap memory.
	defer ZeroBytes(plainBuf[:cap(plainBuf)])

	var chunkIndex uint64
	limit := fe.chunkLimit
	if limit == 0 {
		limit = maxFileChunksPerStream
	}

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if chunkIndex >= limit {
			return sentinelf(ErrTooManyChunks, "stream exceeds the %d-chunk decryption limit", limit)
		}

		_, err := io.ReadFull(src, frameHeader)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				// A well-formed stream always ends with an authenticated final
				// frame; the loop below only exits through that frame's break.
				return sentinelf(ErrInvalidCiphertext, "stream ended prematurely: truncated ciphertext")
			}
			return wrapIf(err, "failed to read frame header")
		}

		isLast := frameHeader[0]
		chunkLen := binary.BigEndian.Uint32(frameHeader[1:])

		if isLast > 0x01 {
			return sentinelf(ErrInvalidCiphertext, "invalid frame flags: isLast=%d (expected 0 or 1)", isLast)
		}
		if int64(chunkLen) > int64(maxEncChunkLen) {
			return sentinelf(ErrInvalidCiphertext, "invalid frame length: %d exceeds maximum chunk size", chunkLen)
		}
		// Every non-final chunk holds a full FileChunkSize plaintext chunk, so its framed
		// length is exactly FileChunkSize + AEAD overhead. Anything else is a malformed or
		// truncated stream and must be rejected before authentication.
		if isLast == 0x00 && int(chunkLen) != maxEncChunkLen {
			return sentinelf(ErrInvalidCiphertext, "invalid frame length: %d (non-final chunk must be %d)", chunkLen, maxEncChunkLen)
		}

		encryptedChunk := encBuf[:chunkLen]
		if _, err := io.ReadFull(src, encryptedChunk); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return sentinelf(ErrInvalidCiphertext, "failed to read encrypted frame payload: truncated ciphertext")
			}
			return wrapIf(err, "failed to read encrypted frame payload")
		}

		computeChunkNonceInto(nonce, baseNonce, chunkIndex)
		computeChunkAADInto(aad, header, contextAAD, chunkIndex, isLast)

		plainChunk, err := activeAEAD.Open(plainBuf[:0], nonce, encryptedChunk, aad)
		if err != nil {
			return wrapSentinel(err, ErrInvalidCiphertext, "failed to authenticate or decrypt chunk")
		}

		if err := writeFull(dst, plainChunk); err != nil {
			return wrapIf(err, "failed to write decrypted data")
		}

		if isLast == 0x01 {
			break
		}
		chunkIndex++
	}

	// Reject trailing bytes: a well-formed stream ends at the final authenticated chunk.
	var trailing [1]byte
	n, err := io.ReadFull(src, trailing[:])
	if n > 0 {
		return sentinelf(ErrInvalidCiphertext, "trailing data after final authenticated chunk")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return wrapIf(err, "failed to check trailing data")
	}

	return nil
}

// syncDir fsyncs a directory so a completed rename is durable across a crash.
// Some platforms (notably Windows) and some filesystems (FUSE/network mounts)
// do not support fsync on directory handles; callers use isDirSyncUnsupported
// to treat those as best-effort rather than failing an otherwise successful write.
func syncDir(path string) error {
	d, err := os.Open(path) // #nosec G304 -- path is the destination directory chosen by the caller.
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()

	if err := d.Sync(); err != nil {
		if runtime.GOOS == "windows" {
			return nil
		}
		return err
	}
	return nil
}

// requireRegularFile rejects sources that are not regular files: os.Open blocks
// forever on a FIFO without a writer, and device or socket sources have no
// well-defined end-of-file. Symlinks are followed, so a link to a regular file
// is accepted.
func requireRegularFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return wrapIf(err, "failed to stat source file")
	}
	if !info.Mode().IsRegular() {
		return sentinelf(ErrNotRegularFile, "%s: mode %s", path, info.Mode().Type())
	}
	return nil
}

// rejectSymlinkInPlace fails an in-place file operation (srcPath and dstPath name
// the same path) when that path is a symlink. The atomic rename would replace
// the link itself, destroying it, and any plaintext at the link target would be
// left behind. Rejecting before the source is opened and before any output is
// produced keeps both the link and its target untouched. A symlinked source with
// a distinct destination remains supported.
func rejectSymlinkInPlace(srcPath, dstPath string) error {
	cleanDst := filepath.Clean(dstPath)
	if filepath.Clean(srcPath) != cleanDst {
		return nil
	}
	info, err := os.Lstat(cleanDst)
	if err != nil {
		return wrapIf(err, "failed to inspect destination path")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return sentinelf(ErrInvalidParameter, "in-place file operation on symlink %s would replace the link and leave plaintext at its target; pass the resolved target path as both source and destination", cleanDst)
	}
	return nil
}

// openRegularSource opens path as a regular file and re-validates the opened
// descriptor. The path is opened through openKeyFile, which uses O_NONBLOCK on
// Unix: a path swapped for a FIFO between the Stat check and the open cannot
// block the caller, and the subsequent fstat rejects the non-regular file. That
// closes the stat/open TOCTOU window that requireRegularFile alone leaves open.
func openRegularSource(path string) (*os.File, error) {
	if err := requireRegularFile(path); err != nil {
		return nil, err
	}
	f, err := openKeyFile(path)
	if err != nil {
		return nil, wrapIf(err, "failed to open source file")
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, wrapIf(err, "failed to stat source file")
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, sentinelf(ErrNotRegularFile, "%s: mode %s", path, info.Mode().Type())
	}
	return f, nil
}

// EncryptFile encrypts srcPath to dstPath with atomic temporary file writes and strict 0600 permissions.
//
// If dstPath already exists it is replaced; srcPath == dstPath performs an
// in-place encryption. The ciphertext is built in a 0600 temporary file next to
// dstPath and renamed into place, so srcPath is never left partially written.
func (fe *AESFileEncryptor) EncryptFile(ctx context.Context, srcPath, dstPath string) error {
	return fe.encryptFile(ctx, srcPath, dstPath, nil)
}

// EncryptFileWithAAD is EncryptFile with caller-supplied associated data. contextAAD is authenticated as
// part of every chunk but is not stored in the output; DecryptFileWithAAD must receive the same bytes.
func (fe *AESFileEncryptor) EncryptFileWithAAD(ctx context.Context, srcPath, dstPath string, contextAAD []byte) error {
	return fe.encryptFile(ctx, srcPath, dstPath, contextAAD)
}

func (fe *AESFileEncryptor) encryptFile(ctx context.Context, srcPath, dstPath string, contextAAD []byte) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := rejectSymlinkInPlace(srcPath, dstPath); err != nil {
		return err
	}
	srcFile, err := openRegularSource(srcPath)
	if err != nil {
		return err
	}
	var srcClosed bool
	closeSrc := func() {
		if !srcClosed {
			_ = srcFile.Close()
			srcClosed = true
		}
	}
	defer closeSrc()

	dstDir := filepath.Dir(dstPath)
	tmpFile, err := os.CreateTemp(dstDir, ".grain-enc-tmp-*")
	if err != nil {
		return wrapIf(err, "failed to create temporary file")
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	// Ensure secure permissions (owner read/write only)
	if err := tmpFile.Chmod(0600); err != nil {
		return wrapIf(err, "failed to set temporary file permissions")
	}

	if err := fe.EncryptStreamWithAAD(ctx, srcFile, tmpFile, contextAAD); err != nil {
		return wrapIf(err, "stream encryption failed")
	}

	// Explicitly close source file before renaming to support in-place encryption (srcPath == dstPath)
	// and prevent file-locking conflicts on Windows.
	closeSrc()

	if err := tmpFile.Sync(); err != nil {
		return wrapIf(err, "failed to flush file to disk")
	}
	if err := tmpFile.Close(); err != nil {
		return wrapIf(err, "failed to close temporary file")
	}

	if err := os.Rename(tmpPath, dstPath); err != nil {
		return wrapIf(err, "failed to atomically rename encrypted file")
	}
	// The destination is installed at this point; make sure the deferred cleanup
	// does not try to remove the (now renamed) temporary path.
	cleanup = false
	if err := syncDir(dstDir); err != nil && !isDirSyncUnsupported(err) {
		return wrapSentinel(err, ErrDirSyncAfterRename, "")
	}
	return nil
}

// DecryptFile decrypts srcPath to dstPath with atomic temporary file writes and strict 0600 permissions.
//
// If dstPath already exists it is replaced; srcPath == dstPath performs an
// in-place decryption. Decrypted bytes are written to a 0600 temporary file in
// dstPath's directory before the rename. On abnormal termination (SIGKILL,
// power loss) that temporary file (.grain-dec-tmp-*) can remain on disk with
// plaintext content, so callers handling sensitive data should use an
// encrypted destination volume and remove such leftovers on startup.
func (fe *AESFileEncryptor) DecryptFile(ctx context.Context, srcPath, dstPath string) error {
	return fe.decryptFile(ctx, srcPath, dstPath, nil)
}

// DecryptFileWithAAD is DecryptFile with caller-supplied associated data. contextAAD must be exactly the
// bytes supplied to EncryptFileWithAAD; a mismatch fails authentication and the destination is not
// modified (the temporary file is discarded).
func (fe *AESFileEncryptor) DecryptFileWithAAD(ctx context.Context, srcPath, dstPath string, contextAAD []byte) error {
	return fe.decryptFile(ctx, srcPath, dstPath, contextAAD)
}

func (fe *AESFileEncryptor) decryptFile(ctx context.Context, srcPath, dstPath string, contextAAD []byte) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := rejectSymlinkInPlace(srcPath, dstPath); err != nil {
		return err
	}
	srcFile, err := openRegularSource(srcPath)
	if err != nil {
		return err
	}
	var srcClosed bool
	closeSrc := func() {
		if !srcClosed {
			_ = srcFile.Close()
			srcClosed = true
		}
	}
	defer closeSrc()

	dstDir := filepath.Dir(dstPath)
	tmpFile, err := os.CreateTemp(dstDir, ".grain-dec-tmp-*")
	if err != nil {
		return wrapIf(err, "failed to create temporary file")
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(0600); err != nil {
		return wrapIf(err, "failed to set temporary file permissions")
	}

	if err := fe.DecryptStreamWithAAD(ctx, srcFile, tmpFile, contextAAD); err != nil {
		return wrapIf(err, "stream decryption failed")
	}

	// Explicitly close source file before renaming to support in-place decryption (srcPath == dstPath)
	// and prevent file-locking conflicts on Windows.
	closeSrc()

	if err := tmpFile.Sync(); err != nil {
		return wrapIf(err, "failed to flush file to disk")
	}
	if err := tmpFile.Close(); err != nil {
		return wrapIf(err, "failed to close temporary file")
	}

	if err := os.Rename(tmpPath, dstPath); err != nil {
		return wrapIf(err, "failed to atomically rename decrypted file")
	}
	// The destination is installed at this point; make sure the deferred cleanup
	// does not try to remove the (now renamed) temporary path.
	cleanup = false
	if err := syncDir(dstDir); err != nil && !isDirSyncUnsupported(err) {
		return wrapSentinel(err, ErrDirSyncAfterRename, "")
	}
	return nil
}

// EncryptFile is a convenience function to encrypt a file with a key.
func EncryptFile(ctx context.Context, key []byte, srcPath, dstPath string) error {
	encryptor, err := NewAESFileEncryptor(key)
	if err != nil {
		return err
	}
	defer encryptor.Zero()
	return encryptor.EncryptFile(ctx, srcPath, dstPath)
}

// DecryptFile is a convenience function to decrypt a file with a key.
func DecryptFile(ctx context.Context, key []byte, srcPath, dstPath string) error {
	encryptor, err := NewAESFileEncryptor(key)
	if err != nil {
		return err
	}
	defer encryptor.Zero()
	return encryptor.DecryptFile(ctx, srcPath, dstPath)
}

// EncryptFileWithAAD is a convenience function to encrypt a file with a key and caller-supplied
// associated data. The same contextAAD must be passed to DecryptFileWithAAD.
func EncryptFileWithAAD(ctx context.Context, key []byte, srcPath, dstPath string, contextAAD []byte) error {
	encryptor, err := NewAESFileEncryptor(key)
	if err != nil {
		return err
	}
	defer encryptor.Zero()
	return encryptor.EncryptFileWithAAD(ctx, srcPath, dstPath, contextAAD)
}

// DecryptFileWithAAD is a convenience function to decrypt a file with a key and caller-supplied
// associated data, which must match the value used at encryption time.
func DecryptFileWithAAD(ctx context.Context, key []byte, srcPath, dstPath string, contextAAD []byte) error {
	encryptor, err := NewAESFileEncryptor(key)
	if err != nil {
		return err
	}
	defer encryptor.Zero()
	return encryptor.DecryptFileWithAAD(ctx, srcPath, dstPath, contextAAD)
}
