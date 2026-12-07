package security

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fillSlots occupies every KDF slot and releases them when the test ends.
func fillSlots(t *testing.T) {
	t.Helper()
	for i := 0; i < KDFConcurrency; i++ {
		kdfSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for i := 0; i < KDFConcurrency; i++ {
			<-kdfSlots
		}
	})
}

func TestKDFSemaphoreHonoursContext(t *testing.T) {
	fillSlots(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, _, err := HashPassword(ctx, "xxxxxxxx"); !errors.Is(err, context.Canceled) {
		t.Fatalf("HashPassword: expected context.Canceled, got %v", err)
	}
	valid := PasswordHashPrefix + "v=19$m=19456,t=2,p=1$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, ok, err := VerifyPassword(ctx, "xxxxxxxx", valid); !errors.Is(err, context.Canceled) || ok {
		t.Fatalf("VerifyPassword: expected context.Canceled, got ok=%v err=%v", ok, err)
	}
}

func TestKDFSlotIsReleased(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := 0; i < KDFConcurrency+1; i++ {
		if _, _, err := HashPassword(ctx, "xxxxxxxx"); err != nil {
			t.Fatalf("hash %d: %v", i, err)
		}
	}
	if len(kdfSlots) != 0 {
		t.Fatalf("%d slots still held after the calls returned", len(kdfSlots))
	}
}
