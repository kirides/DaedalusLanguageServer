package langserver

import (
	"io"
	"io/fs"
	"os"
	"slices"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/encoding"
)

// fileReader reads and decodes whole script files into buffers that are reused
// from file to file. The buffers only ever grow.
type fileReader struct {
	raw  []byte // the file as it is on disk
	text []byte // raw, converted to UTF-8
}

var fileReaderPool = sync.Pool{New: func() any { return &fileReader{} }}

// grow makes b usable up to at least n bytes. The contents are not preserved.
func grow(b []byte, n int) []byte {
	if n <= len(b) {
		return b
	}
	b = slices.Grow(b[:0], n)
	return b[:cap(b)]
}

// readRaw reads the whole file with as few reads as possible.
// The result is only valid until the next call.
func (r *fileReader) readRaw(path string) ([]byte, fs.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}

	// one byte more than the file has, to see the EOF without growing
	r.raw = grow(r.raw, int(stat.Size())+1)
	n := 0
	for {
		if n == len(r.raw) { // the file has grown in the meantime
			r.raw = slices.Grow(r.raw, 4096)
			r.raw = r.raw[:cap(r.raw)]
		}
		read, err := f.Read(r.raw[n:])
		n += read
		if err == io.EOF {
			return r.raw[:n], stat, nil
		}
		if err != nil {
			return nil, nil, err
		}
	}
}

// read returns the content of the file as UTF-8. The returned string is a copy,
// it stays valid when the reader is reused.
func (r *fileReader) read(path string, decoder *encoding.Decoder) (string, fs.FileInfo, error) {
	raw, stat, err := r.readRaw(path)
	if err != nil {
		return "", nil, err
	}
	// all supported code pages are supersets of ASCII
	if isASCII(raw) {
		return string(raw), stat, nil
	}

	// no character of a single byte code page needs more than utf8.UTFMax bytes
	r.text = grow(r.text, len(raw)*utf8.UTFMax)
	decoder.Reset()
	n, _, err := decoder.Transform(r.text, raw, true)
	if err != nil {
		return "", nil, err
	}
	return string(r.text[:n]), stat, nil
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
