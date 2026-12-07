package security

import (
	"context"

	"golang.org/x/crypto/argon2"
)

// KDFConcurrency bounds how many argon2id derivations run at once. Reading a
// send is not rate limited, so without a bound a flood of requests could
// allocate unbounded memory. Peak argon2 memory is KDFConcurrency times the
// configured memory cost (4 x 19 MiB).
const KDFConcurrency = 4

// kdfSlots is the semaphore that enforces KDFConcurrency.
var kdfSlots = make(chan struct{}, KDFConcurrency)

// argon2id derives a 32-byte key with argon2id while holding one KDF slot.
// It returns ctx.Err() if ctx ends before a slot becomes free.
func argon2id(ctx context.Context, password, salt []byte, time, memory uint32, threads uint8) ([]byte, error) {
	select {
	case kdfSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-kdfSlots }()

	return argon2.IDKey(password, salt, time, memory, threads, keyLen), nil
}
