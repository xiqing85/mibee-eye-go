package onvif

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/xiqing85/mibee-eye-go/internal/h264"
)

// loadSnapshotFixture parses testdata/snapshot_idr.h264 — a real, decodable
// one-frame H.264 stream (SPS+PPS+SEI+IDR, generated with
// `ffmpeg -f lavfi -i color -c:v libx264`) — into a keyframe AccessUnit.
func loadSnapshotFixture(t *testing.T) h264.AccessUnit {
	t.Helper()
	blob, err := os.ReadFile("testdata/snapshot_idr.h264")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var nalus []h264.NALU
	for _, raw := range bytes.Split(blob, []byte{0x00, 0x00, 0x01}) {
		// A 4-byte start code leaves its leading 0x00 on the chunk.
		raw = bytes.TrimLeft(raw, "\x00")
		if len(raw) == 0 {
			continue
		}
		nalu := h264.NALU{Type: raw[0] & 0x1F, Data: raw}
		switch nalu.Type {
		case 5:
			nalu.IsIDR = true
		case 7:
			nalu.IsSPS = true
		case 8:
			nalu.IsPPS = true
		}
		nalus = append(nalus, nalu)
	}
	au := h264.AccessUnit{NALUs: nalus}
	for _, n := range nalus {
		if n.IsIDR {
			au.KeyFrame = true
		}
	}
	if !au.KeyFrame {
		t.Fatal("fixture contains no IDR NALU")
	}
	return au
}

// Issue mibee-eye-raspi#26: under the rpicamvid camera mode rpicam-vid owns
// /dev/video0 exclusively, so the rpicam-still tier can never win — the
// snapshot must still surface as JPEG (the ONVIF GetSnapshotUri semantic) by
// transcoding the cached IDR through ffmpeg.
func TestSnapshotJpegViaFFmpegTranscode(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("rpicam-still"); err == nil {
		t.Skip("rpicam-still present: tier 1 would win, not exercising the transcode tier")
	}

	sb := NewSnapshotBuffer(true, "rpicam-still", "ffmpeg")
	sb.Update(loadSnapshotFixture(t))

	data, contentType, err := sb.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if contentType != "image/jpeg" {
		t.Fatalf("content type = %q, want image/jpeg", contentType)
	}
	if len(data) < 100 || data[0] != 0xFF || data[1] != 0xD8 {
		t.Fatalf("output is not a JPEG (len=%d, head 0x%02x 0x%02x)", len(data), data[0], data[1])
	}
}

// When the transcode tier cannot decode (corrupt IDR) the snapshot falls
// back to the raw IDR with the honest video/H264 content type.
func TestSnapshotFallsBackToRawIDRWhenTranscodeFails(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("rpicam-still"); err == nil {
		t.Skip("rpicam-still present: tier 1 would win")
	}

	sb := NewSnapshotBuffer(true, "rpicam-still", "ffmpeg")
	sb.Update(h264.AccessUnit{
		KeyFrame: true,
		NALUs: []h264.NALU{
			{Type: 7, IsSPS: true, Data: []byte{0x67, 0x42, 0x00, 0x0a}},
			{Type: 8, IsPPS: true, Data: []byte{0x68, 0xce, 0x38, 0x80}},
			{Type: 5, IsIDR: true, Data: []byte{0x65, 0x88, 0x84, 0x00, 0x01}},
		},
	})

	data, contentType, err := sb.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if contentType != "video/H264" {
		t.Fatalf("content type = %q, want video/H264", contentType)
	}
	if !bytes.HasPrefix(data, []byte{0x00, 0x00, 0x00, 0x01, 0x67}) {
		t.Fatalf("raw fallback should start with the SPS start code, got % 02x", data[:5])
	}
}

func TestStillArgsCarryDeviceTransform(t *testing.T) {
	// SPEC appendix A #9/#19: tier-1 rpicam-still snapshots must apply the
	// same transform that is baked into the stream, or the JPEG would
	// mismatch the (transformed) video.
	sb := NewSnapshotBuffer(true, "rpicam-still", "ffmpeg")
	if args := sb.stillArgs(); len(args) != 0 {
		t.Fatalf("no transform set, got %v", args)
	}
	sb.SetTransform(90, true, false)
	want := []string{"--rotation", "90", "--hflip"}
	got := sb.stillArgs()
	if len(got) != len(want) {
		t.Fatalf("args = %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("args = %v want %v", got, want)
		}
	}
}

func TestTranscodeArgsUsePipeSafeMuxer(t *testing.T) {
	// Tier-2 transcode runs ffmpeg with BOTH ends on pipes (Annex-B AU on
	// stdin, JPEG on stdout). ffmpeg 7.1.5 (deb13, the Pi image) hangs
	// forever on `-f image2` writing to pipe:1 while reading pipe:0 — the
	// single-frame mjpeg muxer is pipe-safe across every build tested
	// (workstation, CI, Pi). Pinned so the flag can't regress silently
	// again: the hang only shows on the device, green CI proves nothing.
	sb := NewSnapshotBuffer(true, "rpicam-still", "ffmpeg")
	args := sb.transcodeArgs()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-f mjpeg pipe:1") {
		t.Fatalf("transcode args must write via the mjpeg muxer to pipe:1, got %q", joined)
	}
	if strings.Contains(joined, "image2") {
		t.Fatalf("transcode args must not use the image2 muxer (hangs ffmpeg 7.1.5 on pipe:1 with pipe:0 input), got %q", joined)
	}
	if !strings.Contains(joined, "-f h264 -i pipe:0") {
		t.Fatalf("transcode args must read the Annex-B AU from pipe:0, got %q", joined)
	}
	if !strings.Contains(joined, "-frames:v 1") {
		t.Fatalf("transcode args must cap output at one frame, got %q", joined)
	}
}

// fakeFFmpeg writes a shell script that records each invocation and emits a
// minimal JPEG. Used to count transcodes without depending on real ffmpeg.
func fakeFFmpeg(t *testing.T, counter string) string {
	t.Helper()
	path := t.TempDir() + "/ffmpeg"
	script := "#!/bin/sh\n" +
		"echo run >> " + counter + "\n" +
		"sleep 0.3\n" +
		"cat > /dev/null\n" +
		"printf '\\377\\330\\377\\340' \n" +
		"head -c 200 /dev/zero\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	return path
}

// Concurrent snapshot requests must share one transcode, not spawn one
// ffmpeg each: a burst of cold ffmpeg processes starved a loaded Pi 3B
// until every one hit its 10s deadline (field log 2026-12-11).
func TestSnapshotConcurrentRequestsShareOneTranscode(t *testing.T) {
	counter := t.TempDir() + "/runs"
	sb := NewSnapshotBuffer(true, "no-such-still-bin", fakeFFmpeg(t, counter))
	sb.Update(loadSnapshotFixture(t))

	var wg sync.WaitGroup
	results := make([][]byte, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], _, errs[i] = sb.Snapshot()
		}(i)
	}
	wg.Wait()

	runs, _ := os.ReadFile(counter)
	if got := strings.Count(string(runs), "run"); got != 1 {
		t.Fatalf("transcodes = %d, want 1 (concurrent requests must share)", got)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		if len(results[i]) < 100 || results[i][0] != 0xFF || results[i][1] != 0xD8 {
			t.Fatalf("snapshot %d is not a JPEG", i)
		}
	}
}

// A new IDR must invalidate the shared result: the cache is keyed by the AU
// bytes, not by time.
func TestSnapshotNewIDRRetranscodes(t *testing.T) {
	counter := t.TempDir() + "/runs"
	sb := NewSnapshotBuffer(true, "no-such-still-bin", fakeFFmpeg(t, counter))
	au := loadSnapshotFixture(t)
	sb.Update(au)
	if _, _, err := sb.Snapshot(); err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	// Same AU: cached.
	if _, _, err := sb.Snapshot(); err != nil {
		t.Fatalf("second snapshot: %v", err)
	}
	// Different AU bytes: transcode again.
	changed := au
	changed.NALUs = append([]h264.NALU(nil), au.NALUs...)
	changed.NALUs[len(changed.NALUs)-1].Data = append(append([]byte(nil), changed.NALUs[len(changed.NALUs)-1].Data...), 0x00)
	sb.Update(changed)
	if _, _, err := sb.Snapshot(); err != nil {
		t.Fatalf("third snapshot: %v", err)
	}
	runs, _ := os.ReadFile(counter)
	if got := strings.Count(string(runs), "run"); got != 2 {
		t.Fatalf("transcodes = %d, want 2 (same AU cached, new AU reruns)", got)
	}
}
