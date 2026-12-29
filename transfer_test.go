package rasterm

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestKittyTransferString(t *testing.T) {
	tests := []struct {
		v   KittyTransfer
		exp string
	}{
		{KittyTransferDirect, "direct"},
		{KittyTransferFile, "file"},
		{KittyTransferSharedMemory, "shared-memory"},
		{KittyTransfer(99), "unknown"},
	}
	for _, test := range tests {
		if got := test.v.String(); got != test.exp {
			t.Errorf("KittyTransfer(%d).String() = %q, want %q", test.v, got, test.exp)
		}
	}
}

func TestTerminalEncoderTransfer(t *testing.T) {
	term := Terminal{Protocol: Kitty, KittyTransfer: KittyTransferFile}
	k, ok := term.Encoder().(KittyEncoder)
	if !ok {
		t.Fatalf("expected KittyEncoder, got %T", term.Encoder())
	}
	if k.Transfer != KittyTransferFile {
		t.Errorf("expected Transfer=%v, got %v", KittyTransferFile, k.Transfer)
	}
	// WithKittyTransfer(KittyTransferDirect) must override a non-zero default
	k2 := term.Encoder(WithKittyTransfer(KittyTransferDirect)).(KittyEncoder)
	if k2.Transfer != KittyTransferDirect {
		t.Errorf("expected Transfer=%v, got %v", KittyTransferDirect, k2.Transfer)
	}
}

func TestParseRepliesKittyTransfer(t *testing.T) {
	tests := []struct {
		name    string
		replies []string
		exp     KittyTransfer
	}{
		{
			"direct only",
			[]string{"\x1b_Gi=31;OK\x1b\\", "\x1b_Gi=33;ENOENT:missing\x1b\\", "\x1b[?62c"},
			KittyTransferDirect,
		},
		{
			"file transfer",
			[]string{"\x1b_Gi=31;OK\x1b\\", "\x1b_Gi=33;OK\x1b\\", "\x1b[?62c"},
			KittyTransferFile,
		},
		{
			"shared memory preferred over file",
			[]string{"\x1b_Gi=31;OK\x1b\\", "\x1b_Gi=33;OK\x1b\\", "\x1b_Gi=34;OK\x1b\\", "\x1b[?62c"},
			KittyTransferSharedMemory,
		},
		{
			"ignored without kitty",
			[]string{"\x1b_Gi=33;OK\x1b\\", "\x1b[?62c"},
			KittyTransferDirect,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var replies [][]byte
			for _, r := range test.replies {
				replies = append(replies, []byte(r))
			}
			got := parseReplies(replies)
			if got.KittyTransfer != test.exp {
				t.Errorf("expected KittyTransfer=%v, got %v", test.exp, got.KittyTransfer)
			}
		})
	}
}

func TestBuildTermQueriesCleanup(t *testing.T) {
	req, cleanup := buildTermQueries()
	if !strings.Contains(req, "i=31,") || !strings.Contains(req, "i=33,") || !strings.HasSuffix(req, "\x1b[c") {
		t.Fatalf("unexpected query string: %q", req)
	}
	keys, payloads := kittySeqs(req)
	var probePaths []string
	for i, k := range keys {
		switch k["i"] {
		case "33":
			p := decodePayload(t, payloads[i])
			if !strings.Contains(filepath.Base(p), "tty-graphics-protocol") {
				t.Errorf("expected tty-graphics-protocol in temp probe path %q", p)
			}
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("reading temp probe file %q: %v", p, err)
			}
			if len(data) != 3 {
				t.Errorf("expected 3 probe bytes, got %d", len(data))
			}
			probePaths = append(probePaths, p)
		case "34":
			name := decodePayload(t, payloads[i])
			if !strings.HasPrefix(name, "/tty-graphics-protocol") {
				t.Errorf("expected /tty-graphics-protocol prefix in shm probe name %q", name)
			}
			p := filepath.Join("/dev/shm", strings.TrimPrefix(name, "/"))
			probePaths = append(probePaths, p)
		}
	}
	if len(probePaths) == 0 {
		t.Fatalf("expected at least one transfer probe")
	}
	cleanup()
	for _, p := range probePaths {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected probe file %q to be removed, stat err: %v", p, err)
		}
	}
}

func TestKittyTransferFileEncode(t *testing.T) {
	raw := make([]byte, 40*30*3)
	for i := range raw {
		raw[i] = byte(i * 13)
	}
	img := RGB{Image: flatImage(40, 30), Data: raw}

	var buf bytes.Buffer
	w := countWriter{w: &buf}
	enc := KittyEncoder{Transfer: KittyTransferFile, NoNewline: true}
	if err := enc.Encode(&w, img); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if w.writes != 1 {
		t.Errorf("expected 1 write, got %d", w.writes)
	}
	keys, payloads := kittySeqs(buf.String())
	if len(keys) != 1 {
		t.Fatalf("expected 1 escape sequence, got %d", len(keys))
	}
	k := keys[0]
	if k["a"] != "T" || k["f"] != "24" || k["s"] != "40" || k["v"] != "30" || k["t"] != "t" {
		t.Errorf("unexpected keys: %v", k)
	}
	if _, hasO := k["o"]; hasO {
		t.Errorf("expected ZlibAuto to skip compression for file transfer, got keys: %v", k)
	}
	if _, hasM := k["m"]; hasM {
		t.Errorf("expected no chunking key m for file transfer, got keys: %v", k)
	}
	path := decodePayload(t, payloads[0])
	defer func() { _ = os.Remove(path) }()
	if !strings.Contains(filepath.Base(path), "tty-graphics-protocol") {
		t.Errorf("expected tty-graphics-protocol in file name %q", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading transfer file %q: %v", path, err)
	}
	if !bytes.Equal(got, raw) {
		t.Errorf("transfer file payload mismatch: got %d bytes, want %d", len(got), len(raw))
	}
}

func TestKittyTransferFileZlibAlways(t *testing.T) {
	raw := make([]byte, 32*16*3)
	for i := range raw {
		raw[i] = byte(i % 7)
	}
	img := RGB{Image: flatImage(32, 16), Data: raw}

	var buf bytes.Buffer
	enc := KittyEncoder{Transfer: KittyTransferFile, Zlib: ZlibAlways, NoNewline: true}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	keys, payloads := kittySeqs(buf.String())
	if len(keys) != 1 || keys[0]["t"] != "t" || keys[0]["o"] != "z" {
		t.Fatalf("expected t=t and o=z, got: %v", keys)
	}
	path := decodePayload(t, payloads[0])
	defer func() { _ = os.Remove(path) }()
	compressed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading transfer file: %v", err)
	}
	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("opening zlib reader: %v", err)
	}
	defer func() { _ = zr.Close() }()
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("reading zlib payload: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Errorf("decompressed payload mismatch")
	}
}

func TestKittyTransferFileWriteErrorCleansUp(t *testing.T) {
	img := RGB{Image: flatImage(8, 8), Data: make([]byte, 8*8*3)}
	var captured []byte
	errBoom := errors.New("write failed")
	fw := errWriter{
		err: errBoom,
		onWrite: func(p []byte) {
			captured = append([]byte(nil), p...)
		},
	}
	enc := KittyEncoder{Transfer: KittyTransferFile, NoNewline: true}
	if err := enc.Encode(fw, img); !errors.Is(err, errBoom) {
		t.Fatalf("expected %v, got %v", errBoom, err)
	}
	_, payloads := kittySeqs(string(captured))
	if len(payloads) != 1 {
		t.Fatalf("expected 1 sequence, got %d", len(payloads))
	}
	path := decodePayload(t, payloads[0])
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(path)
		t.Errorf("expected temp file %q to be cleaned up on write error, stat err: %v", path, err)
	}
}

func TestKittyTransferFileStream(t *testing.T) {
	raw := make([]byte, 20*10*3)
	img := RGB{Image: flatImage(20, 10), Data: raw}
	var buf bytes.Buffer
	s, err := KittyEncoder{Transfer: KittyTransferFile}.Stream(&buf, img)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	keys, payloads := kittySeqs(buf.String())
	if keys[0]["a"] != "T" || keys[0]["t"] != "t" {
		t.Fatalf("expected a=T,t=t, got: %v", keys[0])
	}
	_ = os.Remove(decodePayload(t, payloads[0]))

	buf.Reset()
	w := countWriter{w: &buf}
	s.w = &w
	if err := s.Draw(img); err != nil {
		t.Fatalf("draw: expected no error, got: %v", err)
	}
	if w.writes != 1 {
		t.Errorf("expected 1 write, got %d", w.writes)
	}
	keys, payloads = kittySeqs(buf.String())
	if keys[0]["a"] != "f" || keys[0]["t"] != "t" {
		t.Fatalf("expected a=f,t=t, got: %v", keys[0])
	}
	_ = os.Remove(decodePayload(t, payloads[0]))
}

func TestKittyTransferFileTmux(t *testing.T) {
	img := RGB{Image: flatImage(40, 40), Data: make([]byte, 40*40*3)}
	var buf bytes.Buffer
	enc := KittyEncoder{Transfer: KittyTransferFile, Tmux: true, Cell: image.Pt(10, 20)}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	seqs, rest := unwrapTmux(t, buf.String())
	keys, payloads := kittySeqs(strings.Join(seqs, ""))
	if len(keys) != 1 || keys[0]["t"] != "t" || keys[0]["U"] != "1" {
		t.Fatalf("expected single virtual t=t sequence, got: %v", keys)
	}
	_ = os.Remove(decodePayload(t, payloads[0]))
	if rows := readPlaceholder(t, strings.TrimSuffix(rest, "\n")); len(rows) != 2 {
		t.Errorf("expected 2 rows of placeholder cells, got %d", len(rows))
	}
}

func TestKittyTransferSharedMemory(t *testing.T) {
	img := RGB{Image: flatImage(8, 8), Data: make([]byte, 8*8*3)}
	var buf bytes.Buffer
	err := KittyEncoder{Transfer: KittyTransferSharedMemory, NoNewline: true}.Encode(&buf, img)
	if runtime.GOOS != "linux" {
		if !errors.Is(err, ErrKittySharedMemoryNotSupported) {
			t.Fatalf("expected %v on %s, got %v", ErrKittySharedMemoryNotSupported, runtime.GOOS, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("expected no error on linux, got: %v", err)
	}
	keys, payloads := kittySeqs(buf.String())
	if len(keys) != 1 || keys[0]["t"] != "s" {
		t.Fatalf("expected single t=s sequence, got: %v", keys)
	}
	name := decodePayload(t, payloads[0])
	if !strings.HasPrefix(name, "/tty-graphics-protocol") {
		t.Errorf("expected /tty-graphics-protocol prefix, got %q", name)
	}
	path := filepath.Join("/dev/shm", strings.TrimPrefix(name, "/"))
	defer func() { _ = os.Remove(path) }()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading shm file %q: %v", path, err)
	}
	if len(got) != len(img.Data) {
		t.Errorf("expected %d bytes, got %d", len(img.Data), len(got))
	}
}

func decodePayload(t *testing.T, b64 string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("decoding base64 payload %q: %v", b64, err)
	}
	return string(raw)
}

type errWriter struct {
	err     error
	onWrite func([]byte)
}

func (w errWriter) Write(p []byte) (int, error) {
	if w.onWrite != nil {
		w.onWrite(p)
	}
	return 0, w.err
}

// BenchmarkKittyTransfer compares Kitty direct base64+zlib transfer against
// temporary file (t=t) and Linux /dev/shm (t=s) transfer on a 1920x1080
// photographic-noise RGB24 frame.
func BenchmarkKittyTransfer(b *testing.B) {
	const w, h = 1920, 1080
	data := make([]byte, w*h*3)
	var x uint32 = 0x12345678
	for i := range data {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		data[i] = byte(x)
	}
	img := RGB{Image: image.NewRGBA(image.Rect(0, 0, w, h)), Data: data}

	transfers := []KittyTransfer{KittyTransferDirect, KittyTransferFile}
	if runtime.GOOS == "linux" {
		transfers = append(transfers, KittyTransferSharedMemory)
	}
	for _, tr := range transfers {
		b.Run(tr.String(), func(b *testing.B) {
			enc := KittyEncoder{Transfer: tr, NoNewline: true}
			var cw countWriter
			var out bytes.Buffer
			b.ReportAllocs()
			for b.Loop() {
				out.Reset()
				cw.w = &out
				if err := enc.Encode(&cw, img); err != nil {
					b.Fatalf("encode: %v", err)
				}
				if tr != KittyTransferDirect {
					b.StopTimer()
					removeTransferPayload(out.Bytes(), tr)
					b.StartTimer()
				}
			}
			b.ReportMetric(float64(cw.writes)/float64(b.N), "writes/op")
			b.ReportMetric(float64(cw.n)/float64(b.N), "bytes/op")
		})
	}
}

func removeTransferPayload(seq []byte, tr KittyTransfer) {
	i := bytes.IndexByte(seq, ';')
	j := bytes.LastIndex(seq, []byte("\x1b\\"))
	if i < 0 || j <= i {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(string(seq[i+1 : j]))
	if err != nil {
		return
	}
	name := string(raw)
	if tr == KittyTransferSharedMemory {
		name = filepath.Join("/dev/shm", strings.TrimPrefix(name, "/"))
	}
	_ = os.Remove(name)
}

func TestKittyTransferUnknownFallsBackDirect(t *testing.T) {
	// A solid 256x256 image (192 KiB) exceeds the ZlibAuto probe size and
	// compresses well. An unknown transfer value must fall back to direct
	// transfer without silently turning off zlib.
	img := RGB{Image: flatImage(256, 256), Data: make([]byte, 256*256*3)}
	var out bytes.Buffer
	err := KittyEncoder{Transfer: KittyTransfer(99), Zlib: ZlibAuto}.Encode(&out, img)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	keys, _ := kittySeqs(out.String())
	if len(keys) == 0 {
		t.Fatal("expected at least one kitty sequence")
	}
	if got := keys[0]["t"]; got != "" {
		t.Errorf("expected direct transfer (no t= key), got t=%q", got)
	}
	if got := keys[0]["o"]; got != "z" {
		t.Errorf("expected ZlibAuto to stay active on direct fallback (o=z), got %v", keys[0])
	}
}
