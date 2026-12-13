package decode

import (
	"bufio"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/GioTld/video-ascii/internal/frame"
)

func TestDecodeImage(t *testing.T) {
	pngBuffer := new(bytes.Buffer)
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	if err := png.Encode(pngBuffer, img); err != nil {
		t.Fatalf("failed to encode PNG: %v", err)
	}

	jpegBuffer := new(bytes.Buffer)
	if err := jpeg.Encode(jpegBuffer, img, nil); err != nil {
		t.Fatalf("failed to encode JPEG: %v", err)
	}

	tests := []struct {
		name    string
		data    []byte
		wantErr bool
	}{
		{
			name:    "valid PNG stream",
			data:    pngBuffer.Bytes(),
			wantErr: false,
		},
		{
			name:    "valid JPEG stream",
			data:    jpegBuffer.Bytes(),
			wantErr: false,
		},
		{
			name:    "invalid image data",
			data:    []byte("invalid image content"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := bytes.NewReader(tt.data)
			f, err := DecodeImage(r)
			if (err != nil) != tt.wantErr {
				t.Fatalf("DecodeImage() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && (f.Width != 10 || f.Height != 10) {
				t.Errorf("got dimensions %dx%d, want 10x10", f.Width, f.Height)
			}
		})
	}
}

func TestDecodeFile(t *testing.T) {
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "test.png")

	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	f, err := os.Create(filePath)
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatalf("failed to encode PNG: %v", err)
	}
	f.Close()

	frame, err := DecodeFile(filePath)
	if err != nil {
		t.Fatalf("DecodeFile() error = %v", err)
	}
	if frame.Width != 20 || frame.Height != 20 {
		t.Errorf("got dimensions %dx%d, want 20x20", frame.Width, frame.Height)
	}

	_, err = DecodeFile(filepath.Join(tempDir, "nonexistent.png"))
	if err == nil {
		t.Error("expected error for non-existent file, got nil")
	}
}

func TestParseRationalFPS(t *testing.T) {
	tests := []struct {
		input   string
		want    float64
		wantErr bool
	}{
		{"24/1", 24.0, false},
		{"30000/1001", 29.97002997002997, false},
		{"25/1", 25.0, false},
		{"0/0", 0, true},
		{"abc/1", 0, true},
		{"notaration", 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parseRationalFPS(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseRationalFPS(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if !tt.wantErr && (got < tt.want-0.001 || got > tt.want+0.001) {
				t.Errorf("parseRationalFPS(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestReadPPMFrame(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		wantErr bool
		wantW   int
		wantH   int
	}{
		{
			name: "valid 2x2 PPM frame",
			input: append(
				[]byte("P6\n2 2\n255\n"),
				// 4 pixels RGB: Red, Green, Blue, White
				255, 0, 0,
				0, 255, 0,
				0, 0, 255,
				255, 255, 255,
			),
			wantErr: false,
			wantW:   2,
			wantH:   2,
		},
		{
			name:    "EOF immediately",
			input:   []byte(""),
			wantErr: true,
		},
		{
			name:    "wrong magic P5",
			input:   []byte("P5\n2 2\n255\n\x00\x00\x00\x00"),
			wantErr: true,
		},
		{
			name:    "invalid dimensions",
			input:   []byte("P6\ninvalid\n255\n"),
			wantErr: true,
		},
		{
			name:    "unexpected maxval",
			input:   []byte("P6\n2 2\n65535\n"),
			wantErr: true,
		},
		{
			name:    "truncated pixel data",
			input:   []byte("P6\n2 2\n255\n\x00\x00"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := bufio.NewReader(bytes.NewReader(tt.input))
			img, err := readPPMFrame(r)
			if (err != nil) != tt.wantErr {
				t.Fatalf("readPPMFrame() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				bounds := img.Bounds()
				if bounds.Dx() != tt.wantW || bounds.Dy() != tt.wantH {
					t.Errorf("got dimensions %dx%d, want %dx%d", bounds.Dx(), bounds.Dy(), tt.wantW, tt.wantH)
				}
				// Verify first pixel (Red)
				rgbaImg, ok := img.(*image.RGBA)
				if !ok {
					t.Fatalf("expected *image.RGBA, got %T", img)
				}
				c := rgbaImg.RGBAAt(0, 0)
				if c.R != 255 || c.G != 0 || c.B != 0 || c.A != 255 {
					t.Errorf("pixel (0,0) = %+v, want R=255, G=0, B=0, A=255", c)
				}
			}
		})
	}
}

func TestDecodeVideoScaled(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required")
	}
	path := filepath.Join(t.TempDir(), "video.mp4")
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=2", "-t", "1", "-c:v", "mpeg4", "-y", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create video fixture: %v: %s", err, output)
	}

	for _, tt := range []struct {
		name      string
		decode    func(string, <-chan struct{}) (<-chan *frame.Frame, <-chan error)
		maxWidth  int
		maxHeight int
	}{
		{name: "original", decode: DecodeVideo, maxWidth: 320, maxHeight: 180},
		{name: "scaled", decode: func(path string, cancel <-chan struct{}) (<-chan *frame.Frame, <-chan error) {
			return DecodeVideoScaled(path, 80, 40, cancel)
		}, maxWidth: 80, maxHeight: 40},
	} {
		t.Run(tt.name, func(t *testing.T) {
			frames, errors := tt.decode(path, nil)
			count := 0
			for frm := range frames {
				count++
				if frm.Width > tt.maxWidth || frm.Height > tt.maxHeight {
					t.Errorf("frame dimensions %dx%d exceed %dx%d", frm.Width, frm.Height, tt.maxWidth, tt.maxHeight)
				}
				if ratio := float64(frm.Width) / float64(frm.Height); ratio < 1.72 || ratio > 1.83 {
					t.Errorf("frame aspect ratio %.3f differs from source", ratio)
				}
			}
			for err := range errors {
				if err != nil {
					t.Fatal(err)
				}
			}
			if count != 2 {
				t.Errorf("decoded %d frames, want 2", count)
			}
		})
	}
}

func TestProbeVideo(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is required")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required")
	}

	tempDir := t.TempDir()
	videoPath := filepath.Join(tempDir, "sample.mp4")

	// Crear video sintético con stream de video y audio
	cmd := exec.Command("ffmpeg", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono",
		"-t", "1",
		"-c:v", "mpeg4",
		"-c:a", "aac",
		"-y", videoPath,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create fixture video: %v: %s", err, output)
	}

	meta, err := ProbeVideo(videoPath)
	if err != nil {
		t.Fatalf("ProbeVideo failed: %v", err)
	}
	if meta.Width != 320 || meta.Height != 180 {
		t.Errorf("got dimensions %dx%d, want 320x180", meta.Width, meta.Height)
	}
	if meta.FPS < 24.9 || meta.FPS > 25.1 {
		t.Errorf("got FPS %f, want ~25.0", meta.FPS)
	}
	if !meta.HasAudio {
		t.Errorf("expected HasAudio to be true")
	}

	// Archivo inexistente debe fallar
	_, err = ProbeVideo(filepath.Join(tempDir, "nonexistent.mp4"))
	if err == nil {
		t.Errorf("expected error for nonexistent file")
	}
}

func TestLoadSubtitles(t *testing.T) {
	tempDir := t.TempDir()
	videoPath := filepath.Join(tempDir, "movie.mp4")
	srtPath := filepath.Join(tempDir, "movie.srt")
	customSrt := filepath.Join(tempDir, "custom.srt")

	srtContent := "1\n00:00:01,000 --> 00:00:04,000\nHello World\n\n"
	if err := os.WriteFile(srtPath, []byte(srtContent), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customSrt, []byte(srtContent), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Explicit subFlag
	entries, err := LoadSubtitles(videoPath, customSrt)
	if err != nil {
		t.Fatalf("LoadSubtitles(customSrt) error: %v", err)
	}
	if len(entries) != 1 || entries[0].Text != "Hello World" {
		t.Errorf("expected 1 entry with 'Hello World', got %+v", entries)
	}

	// 2. Error con subFlag inexistente
	_, err = LoadSubtitles(videoPath, filepath.Join(tempDir, "missing.srt"))
	if err == nil {
		t.Errorf("expected error for missing subFlag")
	}

	// 3. Fallback a mismo nombre video.srt
	entries, err = LoadSubtitles(videoPath, "")
	if err != nil {
		t.Fatalf("LoadSubtitles(auto) error: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("expected 1 auto-loaded entry, got %d", len(entries))
	}

	// 4. Sin subtítulos disponibles
	otherVideo := filepath.Join(tempDir, "other.mp4")
	entries, err = LoadSubtitles(otherVideo, "")
	if err != nil {
		t.Fatalf("LoadSubtitles(none) error: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected 0 entries, got %d", len(entries))
	}
}

