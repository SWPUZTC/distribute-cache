package geecache_test

import (
	"testing"

	"geecache"
)

func TestStringSink(t *testing.T) {
	var got string
	sink := geecache.StringSink(&got)

	if err := sink.SetString("first"); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if got != "first" {
		t.Fatalf("after SetString got %q, want %q", got, "first")
	}

	src := []byte("second")
	if err := sink.SetBytes(src); err != nil {
		t.Fatalf("SetBytes: %v", err)
	}
	src[0] = 'X'
	if got != "second" {
		t.Fatalf("after SetBytes + source mutation got %q, want %q", got, "second")
	}

	if err := sink.SetString("third"); err != nil {
		t.Fatalf("overwrite SetString: %v", err)
	}
	if got != "third" {
		t.Fatalf("after overwrite got %q, want %q", got, "third")
	}
}

func TestByteViewSinkNilPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("ByteViewSink(nil) did not panic")
		}
	}()
	geecache.ByteViewSink(nil)
}

func TestByteViewSink(t *testing.T) {
	var dst geecache.ByteView
	sink := geecache.ByteViewSink(&dst)

	if err := sink.SetString("alpha"); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if dst.String() != "alpha" || dst.Len() != 5 {
		t.Fatalf("after SetString got %q (len %d), want %q", dst.String(), dst.Len(), "alpha")
	}

	src := []byte("beta")
	if err := sink.SetBytes(src); err != nil {
		t.Fatalf("SetBytes: %v", err)
	}
	src[0] = 'Z'
	if dst.String() != "beta" || !dst.EqualBytes([]byte("beta")) {
		t.Fatalf("after SetBytes + source mutation got %q, want %q", dst.String(), "beta")
	}

	if err := sink.SetString("gamma"); err != nil {
		t.Fatalf("overwrite bytes with string: %v", err)
	}
	if !dst.EqualString("gamma") || !dst.EqualBytes([]byte("gamma")) {
		t.Fatalf("after bytes->string overwrite got %q, want %q", dst.String(), "gamma")
	}

	if err := sink.SetBytes([]byte("delta")); err != nil {
		t.Fatalf("overwrite string with bytes: %v", err)
	}
	if !dst.EqualString("delta") || !dst.EqualBytes([]byte("delta")) {
		t.Fatalf("after string->bytes overwrite got %q, want %q", dst.String(), "delta")
	}
}
