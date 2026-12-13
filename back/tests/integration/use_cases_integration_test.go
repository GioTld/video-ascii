package integration_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GioTld/video-ascii/internal/api"
	"github.com/GioTld/video-ascii/internal/ascii"
	"github.com/GioTld/video-ascii/internal/decode"
	"github.com/GioTld/video-ascii/internal/frame"
	"github.com/GioTld/video-ascii/internal/render"
)

var cliBinPath string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "video-ascii-int-bin-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmpDir)

	cliBinPath = filepath.Join(tmpDir, "asciirender")
	// Se compila desde tests/integration hacia ../../cmd/asciirender
	cmd := exec.Command("go", "build", "-o", cliBinPath, "../../cmd/asciirender")
	if out, err := cmd.CombinedOutput(); err != nil {
		panic("failed to build asciirender binary for integration tests: " + err.Error() + "\n" + string(out))
	}

	os.Exit(m.Run())
}

func requireMediaTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required for media integration test", tool)
		}
	}
}

func writeTestGradientPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / max(w-1, 1)),
				G: uint8((y * 255) / max(h-1, 1)),
				B: 128,
				A: 255,
			})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
}

func generateSyntheticMP4(t *testing.T, path string, durationSec string, fps string, withAudio bool) {
	t.Helper()
	requireMediaTools(t)

	args := []string{
		"-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=" + fps,
	}
	if withAudio {
		args = append(args, "-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono")
	}
	args = append(args, "-t", durationSec, "-c:v", "mpeg4")
	if withAudio {
		args = append(args, "-c:a", "aac")
	}
	args = append(args, "-y", path)

	cmd := exec.Command("ffmpeg", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg generate mp4 failed: %v: %s", err, out)
	}
}

// UC-01: Convertir imagen a ASCII en consola (CLI -output y flujo de error).
func TestIntegration_UC01_ImageToASCII(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	outPath := filepath.Join(dir, "ascii.txt")
	writeTestGradientPNG(t, imgPath, 40, 20)

	cmd := exec.Command(cliBinPath, "-width", "20", "-height", "10", "-output", outPath, imgPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CLI failed: %v\n%s", err, out)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 10 {
		t.Fatalf("expected 10 ASCII lines, got %d", len(lines))
	}
	for i, line := range lines {
		if len(line) != 20 {
			t.Errorf("line %d length = %d, want 20", i, len(line))
		}
	}

	// Flujo alterno: archivo inexistente retorna error
	badCmd := exec.Command(cliBinPath, "-output", outPath, filepath.Join(dir, "missing.png"))
	if err := badCmd.Run(); err == nil {
		t.Error("expected non-zero exit code for missing input image")
	}
}

// UC-02: Reproducir video MP4 en consola (pipeline decode -> frame -> ascii -> render).
func TestIntegration_UC02_VideoPlaybackPipeline(t *testing.T) {
	dir := t.TempDir()
	mp4Path := filepath.Join(dir, "clip.mp4")
	generateSyntheticMP4(t, mp4Path, "1", "4", false)

	meta, err := decode.ProbeVideo(mp4Path)
	if err != nil {
		t.Fatalf("ProbeVideo failed: %v", err)
	}
	if meta.Width != 160 || meta.Height != 90 {
		t.Fatalf("unexpected probe dimensions: %dx%d", meta.Width, meta.Height)
	}

	cancel := make(chan struct{})
	rawFrames, errc := decode.DecodeVideo(mp4Path, cancel)
	asciiFrames := make(chan *ascii.CharFrame, 4)

	conv, err := ascii.NewConverter("")
	if err != nil {
		t.Fatalf("NewConverter: %v", err)
	}

	go func() {
		defer close(asciiFrames)
		for raw := range rawFrames {
			rf, err := raw.Resize(32, 12, frame.DefaultFontAspectRatio)
			if err != nil {
				continue
			}
			cf, err := conv.ConvertFrame(rf)
			if err != nil {
				continue
			}
			asciiFrames <- cf
		}
	}()

	var out bytes.Buffer
	opts := render.PlaybackOptions{
		FPS:   meta.FPS,
		Width: 32,
		Title: "uc02-clip.mp4",
		State: render.NewPlaybackState(render.ColorModeNone, ascii.HDModeNone, frame.FitModeContain),
	}

	if err := render.PlayVideo(&out, asciiFrames, opts, cancel, nil); err != nil {
		t.Fatalf("PlayVideo failed: %v", err)
	}
	for err := range errc {
		if err != nil {
			t.Fatalf("DecodeVideo error: %v", err)
		}
	}

	rendered := out.String()
	if !strings.Contains(rendered, "uc02-clip.mp4") || !strings.Contains(rendered, "[PLAYING]") {
		t.Errorf("expected TUI playback header in output")
	}
}

// UC-03: Aplicar filtros visuales en CLI y HTTP API.
func TestIntegration_UC03_FiltersPipeline(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "color.png")
	plainOut := filepath.Join(dir, "plain.txt")
	filteredOut := filepath.Join(dir, "filtered.txt")
	writeTestGradientPNG(t, imgPath, 30, 30)

	if out, err := exec.Command(cliBinPath, "-width", "15", "-height", "10", "-output", plainOut, imgPath).CombinedOutput(); err != nil {
		t.Fatalf("CLI plain failed: %v\n%s", err, out)
	}
	filterSpec := "brightness=1.1,contrast=1.2,sepia,invert,matrix,grayscale,edge"
	if out, err := exec.Command(cliBinPath, "-width", "15", "-height", "10", "-filter", filterSpec, "-output", filteredOut, imgPath).CombinedOutput(); err != nil {
		t.Fatalf("CLI filtered failed: %v\n%s", err, out)
	}

	plainBytes, _ := os.ReadFile(plainOut)
	filteredBytes, _ := os.ReadFile(filteredOut)
	if bytes.Equal(plainBytes, filteredBytes) {
		t.Error("expected filtered ASCII output to differ from unfiltered output")
	}

	// Flujo alterno: filtro inválido debe fallar en CLI y devolver HTTP 400
	if err := exec.Command(cliBinPath, "-filter", "does_not_exist", "-output", filteredOut, imgPath).Run(); err == nil {
		t.Error("expected CLI error on invalid filter")
	}

	srv := httptest.NewServer(api.NewServer())
	defer srv.Close()
	imgBytes, _ := os.ReadFile(imgPath)
	res, err := http.Post(srv.URL+"/render/image?width=15&filter=does_not_exist", "image/png", bytes.NewReader(imgBytes))
	if err != nil {
		t.Fatalf("HTTP POST failed: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("got HTTP %d, want 400 on invalid filter", res.StatusCode)
	}
}

// UC-04: Modos HD (half/braille), color ANSI (24bit/256), rampa personalizada y fit-mode.
func TestIntegration_UC04_HDRenderingColorAndFitModes(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "hd.png")
	writeTestGradientPNG(t, imgPath, 32, 32)

	t.Run("CLI half-block 24bit color", func(t *testing.T) {
		outPath := filepath.Join(dir, "half.txt")
		cmd := exec.Command(cliBinPath,
			"-width", "12", "-height", "8",
			"-hd-mode", "half",
			"-color", "-color-mode", "24bit",
			"-fit-mode", "cover",
			"-output", outPath, imgPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("CLI half-block failed: %v\n%s", err, out)
		}
		raw, _ := os.ReadFile(outPath)
		s := string(raw)
		if !strings.Contains(s, "▀") || !strings.Contains(s, "\033[38;2;") || !strings.Contains(s, "\033[48;2;") {
			t.Errorf("expected half-block char ▀ and 24-bit fg/bg escapes, got %q", s)
		}
	})

	t.Run("CLI braille 256 color", func(t *testing.T) {
		outPath := filepath.Join(dir, "braille.txt")
		cmd := exec.Command(cliBinPath,
			"-width", "10", "-height", "6",
			"-hd-mode", "braille",
			"-color", "-color-mode", "256",
			"-ramp", " .@#",
			"-output", outPath, imgPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("CLI braille failed: %v\n%s", err, out)
		}
		raw, _ := os.ReadFile(outPath)
		s := string(raw)
		if !strings.Contains(s, "\033[38;5;") {
			t.Errorf("expected 256-color escape sequence in braille output")
		}
		hasBraille := false
		for _, r := range s {
			if r >= 0x2800 && r <= 0x28FF {
				hasBraille = true
				break
			}
		}
		if !hasBraille {
			t.Error("expected Unicode Braille characters (U+2800..U+28FF)")
		}
	})
}

// UC-05: Detección de audio MP4 y sincronización de reproducción mediante Master Clock.
func TestIntegration_UC05_AudioMetadataAndMasterClockSync(t *testing.T) {
	dir := t.TempDir()
	mp4Path := filepath.Join(dir, "av.mp4")
	generateSyntheticMP4(t, mp4Path, "1", "10", true)

	meta, err := decode.ProbeVideo(mp4Path)
	if err != nil {
		t.Fatalf("ProbeVideo failed: %v", err)
	}
	if !meta.HasAudio {
		t.Fatalf("expected HasAudio=true for video with AAC stream")
	}

	// Verificar que PlayVideo con Master Clock avanzado descarta frames atrasados (catch-up)
	frames := make(chan *ascii.CharFrame, 5)
	conv, _ := ascii.NewConverter("")
	rf, _ := (&frame.Frame{Image: image.NewRGBA(image.Rect(0, 0, 4, 4)), Width: 4, Height: 4}).Resize(4, 2, 0.5)
	cf, _ := conv.ConvertFrame(rf)
	for i := 0; i < 5; i++ {
		frames <- cf
	}
	close(frames)

	var out bytes.Buffer
	opts := render.PlaybackOptions{
		FPS:   10,
		Width: 20,
		Title: "sync-test",
		Clock: func() time.Duration { return 500 * time.Millisecond },
	}
	if err := render.PlayVideo(&out, frames, opts, make(chan struct{}), nil); err != nil {
		t.Fatalf("PlayVideo with Master Clock failed: %v", err)
	}
	if !strings.Contains(out.String(), "00:00") {
		t.Errorf("expected elapsed clock timestamp in output")
	}
}

// UC-06: Carga de subtítulos SRT externos e incrustados y renderizado sincronizado.
func TestIntegration_UC06_SubtitlesSRTAndEmbedded(t *testing.T) {
	dir := t.TempDir()
	baseMP4 := filepath.Join(dir, "base.mp4")
	subMP4 := filepath.Join(dir, "embedded.mp4")
	srtPath := filepath.Join(dir, "subs.srt")

	generateSyntheticMP4(t, baseMP4, "2", "5", false)

	srtContent := "1\n00:00:00,000 --> 00:00:03,000\nSubtitulo de prueba\n\n"
	if err := os.WriteFile(srtPath, []byte(srtContent), 0644); err != nil {
		t.Fatalf("write srt: %v", err)
	}

	// Muxar pista SRT incrustada (mov_text) dentro de un MP4 real
	muxCmd := exec.Command("ffmpeg", "-loglevel", "error",
		"-i", baseMP4, "-i", srtPath,
		"-c:v", "copy", "-c:s", "mov_text",
		"-y", subMP4,
	)
	if out, err := muxCmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg mux embedded subtitles failed: %v: %s", err, out)
	}

	// Prioridad 3: extracción automática de pista incrustada cuando no hay .srt externo
	entries, err := decode.LoadSubtitles(subMP4, "")
	if err != nil {
		t.Fatalf("LoadSubtitles embedded failed: %v", err)
	}
	if len(entries) == 0 || !strings.Contains(entries[0].Text, "Subtitulo de prueba") {
		t.Fatalf("expected embedded subtitle 'Subtitulo de prueba', got %+v", entries)
	}

	// Integrar subtítulos reales en PlayVideo
	conv, _ := ascii.NewConverter("")
	rf, _ := (&frame.Frame{Image: image.NewRGBA(image.Rect(0, 0, 8, 8)), Width: 8, Height: 8}).Resize(8, 4, 0.5)
	cf, _ := conv.ConvertFrame(rf)
	frames := make(chan *ascii.CharFrame, 1)
	frames <- cf
	close(frames)

	var out bytes.Buffer
	opts := render.PlaybackOptions{
		FPS:   24,
		Width: 40,
		Clock: func() time.Duration { return 500 * time.Millisecond },
	}
	if err := render.PlayVideo(&out, frames, opts, make(chan struct{}), entries); err != nil {
		t.Fatalf("PlayVideo with subtitles failed: %v", err)
	}
	if !strings.Contains(out.String(), "Subtitulo de prueba") {
		t.Errorf("expected subtitle text rendered in TUI output")
	}
}

// UC-07: Servidor HTTP completo (upload MP4 temporal + streaming SSE de frames).
func TestIntegration_UC07_HTTPServerUploadAndSSEStream(t *testing.T) {
	dir := t.TempDir()
	mp4Path := filepath.Join(dir, "upload.mp4")
	generateSyntheticMP4(t, mp4Path, "1", "4", false)

	srv := httptest.NewServer(api.NewServer())
	defer srv.Close()

	// 1. Subir video por POST /upload/video
	mp4Bytes, err := os.ReadFile(mp4Path)
	if err != nil {
		t.Fatalf("read mp4: %v", err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "upload.mp4")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(mp4Bytes); err != nil {
		t.Fatalf("write form bytes: %v", err)
	}
	mw.Close()

	uploadResp, err := http.Post(srv.URL+"/upload/video", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST /upload/video failed: %v", err)
	}
	defer uploadResp.Body.Close()
	if uploadResp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(uploadResp.Body)
		t.Fatalf("upload status = %d, body = %s", uploadResp.StatusCode, raw)
	}

	var uploaded struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(uploadResp.Body).Decode(&uploaded); err != nil || uploaded.ID == "" {
		t.Fatalf("invalid upload response: id=%q err=%v", uploaded.ID, err)
	}

	// 2. Consumir stream SSE en GET /render/video?id=...
	streamResp, err := http.Get(srv.URL + "/render/video?id=" + uploaded.ID + "&width=24&height=12&color=true")
	if err != nil {
		t.Fatalf("GET /render/video failed: %v", err)
	}
	defer streamResp.Body.Close()

	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", streamResp.StatusCode)
	}
	if ct := streamResp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if streamResp.Header.Get("X-Video-FPS") == "" {
		t.Error("expected X-Video-FPS header")
	}

	scanner := bufio.NewScanner(streamResp.Body)
	frameEvents := 0
	for scanner.Scan() {
		if scanner.Text() == "event: frame" {
			frameEvents++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("reading SSE stream: %v", err)
	}
	if frameEvents == 0 {
		t.Error("expected at least 1 SSE frame event from /render/video")
	}
}

// UC-08: Capacidad parcial de seek en backend (DecodeVideoFrom desde timestamp).
func TestIntegration_UC08_SeekFromTimestampBackend(t *testing.T) {
	dir := t.TempDir()
	mp4Path := filepath.Join(dir, "seek.mp4")
	generateSyntheticMP4(t, mp4Path, "2", "5", false) // 10 frames totales aprox

	fromStart, errs1 := decode.DecodeVideo(mp4Path, nil)
	totalCount := 0
	for range fromStart {
		totalCount++
	}
	for err := range errs1 {
		if err != nil {
			t.Fatalf("DecodeVideo error: %v", err)
		}
	}

	fromMid, errs2 := decode.DecodeVideoFrom(mp4Path, 1.0, nil)
	seekCount := 0
	for range fromMid {
		seekCount++
	}
	for err := range errs2 {
		if err != nil {
			t.Fatalf("DecodeVideoFrom error: %v", err)
		}
	}

	if seekCount == 0 || seekCount >= totalCount {
		t.Errorf("expected DecodeVideoFrom(1.0s) to yield fewer frames than full video (seek=%d, total=%d)", seekCount, totalCount)
	}
}
