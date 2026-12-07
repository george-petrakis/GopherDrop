package ratelimit

import "testing"

func TestBurstThenDeny(t *testing.T) {
	l := New(CreateRate, CreateBurst)
	for i := 0; i < CreateBurst; i++ {
		if !l.Allow() {
			t.Fatalf("call %d should be allowed within the burst", i+1)
		}
	}
	if l.Allow() {
		t.Fatal("call after the burst should be denied")
	}
}

func TestResetRefillsBucket(t *testing.T) {
	l := New(CreateRate, CreateBurst)
	for i := 0; i < CreateBurst; i++ {
		l.Allow()
	}
	if l.Allow() {
		t.Fatal("bucket should be empty before Reset")
	}
	l.Reset()
	for i := 0; i < CreateBurst; i++ {
		if !l.Allow() {
			t.Fatalf("call %d after Reset should be allowed", i+1)
		}
	}
	if l.Allow() {
		t.Fatal("bucket should be empty again after consuming the refill")
	}
}

func TestCreateIsShared(t *testing.T) {
	Create.Reset()
	t.Cleanup(Create.Reset)
	for i := 0; i < CreateBurst; i++ {
		Create.Allow()
	}
	if Create.Allow() {
		t.Fatal("shared bucket should be exhausted")
	}
}
