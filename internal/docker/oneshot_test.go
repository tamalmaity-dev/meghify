package docker

import (
	"strings"
	"testing"
)

func TestLimitedBuffer(t *testing.T) {
	b := &limitedBuffer{limit: 5}
	if n, err := b.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("Write() = %d, %v", n, err)
	}
	if b.String() != "abc" {
		t.Fatalf("String() = %q", b.String())
	}
	// The full chunk is reported as written even when only part is kept, so
	// the demultiplexer never treats a cap as a broken stream.
	if n, _ := b.Write([]byte("defgh")); n != 5 {
		t.Fatalf("Write() = %d, want 5", n)
	}
	got := b.String()
	if !strings.HasPrefix(got, "abcde") || !strings.HasSuffix(got, "…") {
		t.Fatalf("String() = %q, want a truncated prefix", got)
	}
}

func TestLimitedBufferDefaultLimit(t *testing.T) {
	b := &limitedBuffer{}
	if _, err := b.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if b.String() != "hello" {
		t.Fatalf("String() = %q", b.String())
	}
}
