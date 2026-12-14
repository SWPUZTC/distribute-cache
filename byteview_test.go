package geecache_test

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"geecache"
)

type viewFactory struct {
	name string
	make func(t *testing.T, s string) geecache.ByteView
}

var byteViewFactories = []viewFactory{
	{
		name: "from-string",
		make: func(t *testing.T, s string) geecache.ByteView {
			t.Helper()
			var v geecache.ByteView
			if err := geecache.ByteViewSink(&v).SetString(s); err != nil {
				t.Fatalf("SetString(%q): %v", s, err)
			}
			return v
		},
	},
	{
		name: "from-bytes",
		make: func(t *testing.T, s string) geecache.ByteView {
			t.Helper()
			var v geecache.ByteView
			if err := geecache.ByteViewSink(&v).SetBytes([]byte(s)); err != nil {
				t.Fatalf("SetBytes(%q): %v", s, err)
			}
			return v
		},
	},
}

type shortWriter struct {
	limit int
}

func (w shortWriter) Write(p []byte) (int, error) {
	if len(p) > w.limit {
		return w.limit, nil
	}
	return len(p), nil
}

type errWriter struct {
	n   int
	err error
}

func (w errWriter) Write([]byte) (int, error) {
	return w.n, w.err
}

func TestByteViewAccessors(t *testing.T) {
	const payload = "hello world"

	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, payload)

			if got := v.Len(); got != len(payload) {
				t.Errorf("Len() = %d, want %d", got, len(payload))
			}
			if got := v.String(); got != payload {
				t.Errorf("String() = %q, want %q", got, payload)
			}
			if got := v.ByteSlice(); !bytes.Equal(got, []byte(payload)) {
				t.Errorf("ByteSlice() = %q, want %q", got, payload)
			}
			for i := range len(payload) {
				if got := v.At(i); got != payload[i] {
					t.Errorf("At(%d) = %q, want %q", i, got, payload[i])
				}
			}
		})
	}

	t.Run("zero-value", func(t *testing.T) {
		var v geecache.ByteView
		if v.Len() != 0 {
			t.Errorf("Len() = %d, want 0", v.Len())
		}
		if v.String() != "" {
			t.Errorf("String() = %q, want empty", v.String())
		}
		if got := v.ByteSlice(); len(got) != 0 {
			t.Errorf("ByteSlice() = %q, want empty", got)
		}
	})
}

func TestByteViewImmutability(t *testing.T) {
	src := []byte("immutable")
	var fromBytes geecache.ByteView
	if err := geecache.ByteViewSink(&fromBytes).SetBytes(src); err != nil {
		t.Fatalf("SetBytes: %v", err)
	}
	src[0] = 'X'
	if got := fromBytes.String(); got != "immutable" {
		t.Fatalf("mutating source slice altered ByteView: got %q, want %q", got, "immutable")
	}

	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, "immutable")
			out := v.ByteSlice()
			out[0] = 'Z'
			if got := v.String(); got != "immutable" {
				t.Errorf("mutating ByteSlice() altered String(): got %q, want %q", got, "immutable")
			}
			if got := v.ByteSlice(); !bytes.Equal(got, []byte("immutable")) {
				t.Errorf("mutating ByteSlice() altered subsequent ByteSlice(): got %q, want %q", got, "immutable")
			}
		})
	}
}

func TestByteViewSliceAndSliceFrom(t *testing.T) {
	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, "abcdef")

			if got := v.Slice(1, 4).String(); got != "bcd" {
				t.Errorf("Slice(1, 4) = %q, want %q", got, "bcd")
			}
			if got := v.Slice(2, 2); got.Len() != 0 || got.String() != "" {
				t.Errorf("Slice(2, 2) = %q (len %d), want empty", got.String(), got.Len())
			}
			if got := v.SliceFrom(3).String(); got != "def" {
				t.Errorf("SliceFrom(3) = %q, want %q", got, "def")
			}
			if got := v.SliceFrom(6); got.Len() != 0 || got.String() != "" {
				t.Errorf("SliceFrom(6) = %q (len %d), want empty", got.String(), got.Len())
			}
		})
	}

	var empty geecache.ByteView
	if got := empty.Slice(0, 0); got.Len() != 0 {
		t.Errorf("empty.Slice(0, 0).Len() = %d, want 0", got.Len())
	}
	if got := empty.SliceFrom(0); got.Len() != 0 {
		t.Errorf("empty.SliceFrom(0).Len() = %d, want 0", got.Len())
	}
}

func TestByteViewCopy(t *testing.T) {
	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, "abcdef")

			short := make([]byte, 3)
			if n := v.Copy(short); n != 3 || string(short) != "abc" {
				t.Errorf("Copy(short) = (%d, %q), want (3, %q)", n, short, "abc")
			}

			exact := make([]byte, 6)
			if n := v.Copy(exact); n != 6 || string(exact) != "abcdef" {
				t.Errorf("Copy(exact) = (%d, %q), want (6, %q)", n, exact, "abcdef")
			}

			long := []byte("__________")
			if n := v.Copy(long); n != 6 || string(long) != "abcdef____" {
				t.Errorf("Copy(long) = (%d, %q), want (6, %q)", n, long, "abcdef____")
			}
		})
	}

	var empty geecache.ByteView
	buf := []byte("____")
	if n := empty.Copy(buf); n != 0 || string(buf) != "____" {
		t.Errorf("empty.Copy = (%d, %q), want (0, %q)", n, buf, "____")
	}
}

func TestByteViewEquality(t *testing.T) {
	strView := byteViewFactories[0].make(t, "hello")
	bytesView := byteViewFactories[1].make(t, "hello")
	sameLenDiff := byteViewFactories[0].make(t, "hella")
	diffLen := byteViewFactories[1].make(t, "hell")

	if !strView.Equal(bytesView) || !bytesView.Equal(strView) {
		t.Error("cross-representation Equal returned false for identical payloads")
	}
	if !strView.Equal(strView) || !bytesView.Equal(bytesView) {
		t.Error("same-representation Equal returned false for identical payloads")
	}

	for _, pair := range []struct {
		name string
		v    geecache.ByteView
	}{
		{"from-string", strView},
		{"from-bytes", bytesView},
	} {
		t.Run(pair.name, func(t *testing.T) {
			if !pair.v.EqualString("hello") {
				t.Error("EqualString(hello) = false, want true")
			}
			if pair.v.EqualString("hella") || pair.v.EqualString("hell") {
				t.Error("EqualString matched unequal strings")
			}
			if !pair.v.EqualBytes([]byte("hello")) {
				t.Error("EqualBytes(hello) = false, want true")
			}
			if pair.v.EqualBytes([]byte("hella")) || pair.v.EqualBytes([]byte("hell")) {
				t.Error("EqualBytes matched unequal slices")
			}
			if pair.v.Equal(sameLenDiff) || pair.v.Equal(diffLen) {
				t.Error("Equal matched unequal ByteViews")
			}
		})
	}

	empties := []geecache.ByteView{
		{},
		byteViewFactories[0].make(t, ""),
		byteViewFactories[1].make(t, ""),
	}
	for i, a := range empties {
		for j, b := range empties {
			if !a.Equal(b) {
				t.Errorf("empty[%d].Equal(empty[%d]) = false, want true", i, j)
			}
		}
		if !a.EqualString("") || !a.EqualBytes(nil) || !a.EqualBytes([]byte{}) {
			t.Errorf("empty[%d] failed empty string/bytes equality", i)
		}
		if a.EqualString("x") || a.EqualBytes([]byte("x")) {
			t.Errorf("empty[%d] matched non-empty payload", i)
		}
	}
}

func TestByteViewReader(t *testing.T) {
	const payload = "0123456789"

	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, payload)
			r := v.Reader()

			all, err := io.ReadAll(r)
			if err != nil || string(all) != payload {
				t.Fatalf("ReadAll = (%q, %v), want (%q, nil)", all, err, payload)
			}

			pos, err := r.Seek(4, io.SeekStart)
			if err != nil || pos != 4 {
				t.Fatalf("Seek(4, SeekStart) = (%d, %v), want (4, nil)", pos, err)
			}
			rest, err := io.ReadAll(r)
			if err != nil || string(rest) != "456789" {
				t.Fatalf("ReadAll after SeekStart = (%q, %v), want (%q, nil)", rest, err, "456789")
			}

			pos, err = r.Seek(-3, io.SeekEnd)
			if err != nil || pos != 7 {
				t.Fatalf("Seek(-3, SeekEnd) = (%d, %v), want (7, nil)", pos, err)
			}
			tail, err := io.ReadAll(r)
			if err != nil || string(tail) != "789" {
				t.Fatalf("ReadAll after SeekEnd = (%q, %v), want (%q, nil)", tail, err, "789")
			}
		})
	}

	var empty geecache.ByteView
	got, err := io.ReadAll(empty.Reader())
	if err != nil || len(got) != 0 {
		t.Fatalf("empty.Reader() ReadAll = (%q, %v), want empty, nil", got, err)
	}
}

func TestByteViewReadAt(t *testing.T) {
	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, "abcdef")

			buf := make([]byte, 3)
			n, err := v.ReadAt(buf, -1)
			if n != 0 || err == nil || !strings.Contains(err.Error(), "invalid offset") {
				t.Errorf("ReadAt(off=-1) = (%d, %v), want (0, error containing %q)", n, err, "invalid offset")
			}

			n, err = v.ReadAt(buf, 1)
			if n != 3 || err != nil || string(buf) != "bcd" {
				t.Errorf("ReadAt(off=1, len=3) = (%d, %q, %v), want (3, %q, nil)", n, buf, err, "bcd")
			}

			partial := make([]byte, 4)
			n, err = v.ReadAt(partial, 4)
			if n != 2 || !errors.Is(err, io.EOF) || string(partial[:n]) != "ef" {
				t.Errorf("ReadAt(off=4, len=4) = (%d, %q, %v), want (2, %q, io.EOF)", n, partial[:n], err, "ef")
			}

			for _, tc := range []struct {
				name string
				p    []byte
				off  int64
			}{
				{"at-len-empty-buf", make([]byte, 0), 6},
				{"at-len-nonempty-buf", make([]byte, 2), 6},
				{"past-len-empty-buf", make([]byte, 0), 10},
				{"past-len-nonempty-buf", make([]byte, 2), 10},
			} {
				n, err := v.ReadAt(tc.p, tc.off)
				if n != 0 || !errors.Is(err, io.EOF) {
					t.Errorf("ReadAt(%s) = (%d, %v), want (0, io.EOF)", tc.name, n, err)
				}
			}
		})
	}

	var empty geecache.ByteView
	for _, p := range [][]byte{{}, make([]byte, 2)} {
		n, err := empty.ReadAt(p, 0)
		if n != 0 || !errors.Is(err, io.EOF) {
			t.Errorf("empty.ReadAt(len=%d, off=0) = (%d, %v), want (0, io.EOF)", len(p), n, err)
		}
	}
}

func TestByteViewWriteTo(t *testing.T) {
	sentinel := errors.New("write failed")

	for _, f := range byteViewFactories {
		t.Run(f.name, func(t *testing.T) {
			v := f.make(t, "abcdef")

			var buf bytes.Buffer
			n, err := v.WriteTo(&buf)
			if err != nil || n != 6 || buf.String() != "abcdef" {
				t.Errorf("WriteTo(Buffer) = (%d, %q, %v), want (6, %q, nil)", n, buf.String(), err, "abcdef")
			}

			n, err = v.WriteTo(shortWriter{limit: 2})
			if n != 2 || !errors.Is(err, io.ErrShortWrite) {
				t.Errorf("WriteTo(shortWriter) = (%d, %v), want (2, io.ErrShortWrite)", n, err)
			}

			n, err = v.WriteTo(errWriter{n: 3, err: sentinel})
			if n != 3 || !errors.Is(err, sentinel) {
				t.Errorf("WriteTo(errWriter) = (%d, %v), want (3, %v)", n, err, sentinel)
			}
		})
	}

	var empty geecache.ByteView
	var buf bytes.Buffer
	n, err := empty.WriteTo(&buf)
	if err != nil || n != 0 || buf.Len() != 0 {
		t.Errorf("empty.WriteTo(Buffer) = (%d, %q, %v), want (0, empty, nil)", n, buf.String(), err)
	}
}
