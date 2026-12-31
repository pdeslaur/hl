package wire

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// blob is a Blob of size bytes whose reader returns data.
func blob(name, data string, size int64) Blob {
	return Blob{SHA256: name, Size: size, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(data)), nil
	}}
}

func TestDrain(t *testing.T) {
	first, second := strings.Repeat("1", 2000), strings.Repeat("2", 2000)
	var buf bytes.Buffer
	if err := WriteApply(&buf, []*Resolved{{Host: "h"}}, []Blob{
		blob("first", first, int64(len(first))),
		blob("second", second, int64(len(second))),
	}); err != nil {
		t.Fatal(err)
	}
	stream := buf.Bytes()

	t.Run("unread blobs", func(t *testing.T) {
		in := bytes.NewReader(stream)
		bundles, r, err := ReadApply(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(bundles) != 1 || bundles[0].Host != "h" {
			t.Errorf("bundles = %+v, want one for host h", bundles)
		}
		if err := r.Drain(); err != nil {
			t.Fatal(err)
		}
		if in.Len() != 0 {
			t.Errorf("Drain left %d bytes unread", in.Len())
		}
		if _, _, err := r.Next(); err != io.EOF {
			t.Errorf("Next after Drain: %v, want io.EOF", err)
		}
	})

	t.Run("cut inside a blob", func(t *testing.T) {
		cut := bytes.Index(stream, []byte(second)) + len(second)/2
		_, r, err := ReadApply(bytes.NewReader(stream[:cut]))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Drain(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("Drain: %v, want io.ErrUnexpectedEOF", err)
		}
	})
}

func TestWriteApplyBadBlob(t *testing.T) {
	errOpen, errRead := errors.New("open failed"), errors.New("read failed")
	good := blob("good", "good", 4)
	for _, tc := range []struct {
		name string
		bad  Blob
		is   error  // the error it wraps, if any
		want string // the whole message, if is is nil
	}{
		{
			name: "open fails",
			bad:  Blob{SHA256: "bad", Size: 6, Open: func() (io.ReadCloser, error) { return nil, errOpen }},
			is:   errOpen,
		},
		{
			name: "read fails",
			bad: Blob{SHA256: "bad", Size: 6, Open: func() (io.ReadCloser, error) {
				return io.NopCloser(io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(errRead))), nil
			}},
			is: errRead,
		},
		{name: "longer", bad: blob("bad", "abcdefghi", 6), is: tar.ErrWriteTooLong},
		{name: "shorter", bad: blob("bad", "abc", 6), want: "blob bad: read 3 bytes, want 6"},
	} {
		for _, order := range []struct {
			name  string
			blobs []Blob
		}{
			{"before another", []Blob{tc.bad, good}},
			{"last", []Blob{good, tc.bad}},
		} {
			t.Run(tc.name+"/"+order.name, func(t *testing.T) {
				err := WriteApply(io.Discard, nil, order.blobs)
				if err == nil {
					t.Fatal("WriteApply succeeded")
				}
				if !strings.HasPrefix(err.Error(), "blob bad: ") {
					t.Errorf("error %q doesn't name the blob", err)
				}
				if tc.is != nil && !errors.Is(err, tc.is) {
					t.Errorf("error %q doesn't wrap %q", err, tc.is)
				}
				if tc.want != "" && err.Error() != tc.want {
					t.Errorf("error %q, want %q", err, tc.want)
				}
			})
		}
	}
}

// tarOf returns a tar of entries, each a name and its contents.
func tarOf(t *testing.T, entries ...[2]string) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o600, Size: int64(len(e[1]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, e[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestReadApplyRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		in         io.Reader
	}{
		{"empty input", "reading bundles.json: EOF", strings.NewReader("")},
		{"wrong first entry", `first entry is "blobs/abc"`, tarOf(t, [2]string{"blobs/abc", "[]"})},
		{"malformed JSON", "decoding bundles.json: ", tarOf(t, [2]string{"bundles.json", "[{"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ReadApply(tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ReadApply: %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func TestNextRefuses(t *testing.T) {
	for _, tc := range []struct{ name, entry string }{
		{"outside blobs", "other/abc"},
		{"no hash", "blobs/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Without contents: tar takes a name ending in a slash for a
			// directory.
			_, r, err := ReadApply(tarOf(t, [2]string{"bundles.json", "[]"}, [2]string{tc.entry, ""}))
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := r.Next(); err == nil || !strings.Contains(err.Error(), "unexpected entry") {
				t.Errorf("Next: %v, want it to refuse %q", err, tc.entry)
			}
		})
	}
}
