package render

import (
	"bytes"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/GioTld/video-ascii/internal/ascii"
	"github.com/GioTld/video-ascii/internal/frame"
	"github.com/GioTld/video-ascii/internal/subtitle"
)

func TestRenderImage(t *testing.T) {
	sampleFrame := &ascii.CharFrame{
		Width:  2,
		Height: 1,
		Cells: [][]ascii.Cell{
			{
				{Char: 'A', Color: color.RGBA{R: 255, G: 0, B: 0, A: 255}},
				{Char: 'B', Color: color.RGBA{R: 0, G: 255, B: 0, A: 255}},
			},
		},
	}

	t.Run("renders without color", func(t *testing.T) {
		buf := new(bytes.Buffer)
		err := RenderImage(buf, sampleFrame, ColorModeNone)
		if err != nil {
			t.Fatalf("RenderImage() error = %v", err)
		}
		if buf.String() != "AB\n" {
			t.Errorf("got %q, want %q", buf.String(), "AB\n")
		}
	})

	t.Run("renders 24bit color with RLE", func(t *testing.T) {
		buf := new(bytes.Buffer)
		err := RenderImage(buf, sampleFrame, ColorMode24Bit)
		if err != nil {
			t.Fatalf("RenderImage() error = %v", err)
		}
		output := buf.String()
		if !strings.Contains(output, "\033[38;2;255;0;0mA") {
			t.Errorf("missing red 24bit escape code in %q", output)
		}
		if !strings.Contains(output, "\033[38;2;0;255;0mB") {
			t.Errorf("missing green 24bit escape code in %q", output)
		}
		if !strings.HasSuffix(output, "\033[0m\n") {
			t.Errorf("missing reset escape code at end in %q", output)
		}
	})

	t.Run("nil writer returns error", func(t *testing.T) {
		if err := RenderImage(nil, sampleFrame, ColorModeNone); err == nil {
			t.Error("expected error for nil writer, got nil")
		}
	})

	t.Run("nil frame returns error", func(t *testing.T) {
		buf := new(bytes.Buffer)
		if err := RenderImage(buf, nil, ColorModeNone); err == nil {
			t.Error("expected error for nil frame, got nil")
		}
	})
}

func TestRGBToANSI256(t *testing.T) {
	if code := RGBToANSI256(0, 0, 0); code != 16 {
		t.Errorf("RGBToANSI256(0,0,0) = %d, want 16", code)
	}
	if code := RGBToANSI256(255, 0, 0); code != 196 {
		t.Errorf("RGBToANSI256(255,0,0) = %d, want 196", code)
	}
}

func TestPlayVideo_CancelImmediately(t *testing.T) {
	frames := make(chan *ascii.CharFrame)
	cancel := make(chan struct{})
	close(cancel)

	buf := new(bytes.Buffer)
	opts := PlaybackOptions{FPS: 24}

	err := PlayVideo(buf, frames, opts, cancel, nil)
	if err != nil {
		t.Fatalf("PlayVideo() unexpected error: %v", err)
	}
}

func TestPlayVideo_ClosedChannel(t *testing.T) {
	frames := make(chan *ascii.CharFrame)
	cancel := make(chan struct{})
	close(frames)

	buf := new(bytes.Buffer)
	opts := PlaybackOptions{FPS: 24}

	done := make(chan error, 1)
	go func() {
		done <- PlayVideo(buf, frames, opts, cancel, nil)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PlayVideo() unexpected error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayVideo() did not return after channel was closed")
	}
}

func TestGetTerminalSize(t *testing.T) {
	w, h, err := GetTerminalSize()
	if err == nil {
		if w <= 0 || h <= 0 {
			t.Errorf("GetTerminalSize() returned invalid dimensions %dx%d", w, h)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	if got := formatDuration(75 * time.Second); got != "01:15" {
		t.Errorf("formatDuration(75s) = %q, want '01:15'", got)
	}
}

// ─── Tests nuevos: cobertura de FormatFrameANSI, RenderLines, PlayVideo ───────

// makeFrame construye un CharFrame mínimo para tests.
func makeFrame(char rune, fg color.RGBA, bg *color.RGBA) *ascii.CharFrame {
	return &ascii.CharFrame{
		Width:  2,
		Height: 1,
		Cells: [][]ascii.Cell{
			{
				{Char: char, Color: fg, BgColor: bg},
				{Char: char, Color: fg, BgColor: bg},
			},
		},
	}
}

func TestFormatFrameANSI_NilAndEmpty(t *testing.T) {
	if lines := FormatFrameANSI(nil, ColorMode24Bit); lines != nil {
		t.Errorf("expected nil for nil frame, got %v", lines)
	}
	empty := &ascii.CharFrame{Width: 0, Height: 0}
	if lines := FormatFrameANSI(empty, ColorMode24Bit); lines != nil {
		t.Errorf("expected nil for empty frame, got %v", lines)
	}
}

func TestFormatFrameANSI_ColorMode256(t *testing.T) {
	fg := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	frm := makeFrame('X', fg, nil)
	lines := FormatFrameANSI(frm, ColorMode256)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	// Debe contener escape de 256 colores fg: \033[38;5;
	if !strings.Contains(lines[0], "\033[38;5;") {
		t.Errorf("expected 256-color fg escape in %q", lines[0])
	}
	// Debe terminar con reset
	if !strings.Contains(lines[0], "\033[0m") {
		t.Errorf("expected reset escape in %q", lines[0])
	}
}

func TestFormatFrameANSI_256_WithBgColor(t *testing.T) {
	fg := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	bg := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	frm := makeFrame('▀', fg, &bg)
	lines := FormatFrameANSI(frm, ColorMode256)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	// Debe tener escape de fondo 256: \033[48;5;
	if !strings.Contains(lines[0], "\033[48;5;") {
		t.Errorf("expected 256-color bg escape in %q", lines[0])
	}
}

func TestFormatFrameANSI_24Bit_WithBgColor(t *testing.T) {
	fg := color.RGBA{R: 10, G: 20, B: 30, A: 255}
	bg := color.RGBA{R: 50, G: 60, B: 70, A: 255}
	frm := makeFrame('▀', fg, &bg)
	lines := FormatFrameANSI(frm, ColorMode24Bit)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	// Debe contener escape de fondo 24bit: \033[48;2;
	if !strings.Contains(lines[0], "\033[48;2;") {
		t.Errorf("expected 24bit bg escape in %q", lines[0])
	}
}

func TestFormatFrameANSI_RLE_NoBgReset(t *testing.T) {
	// Primera celda con BgColor, segunda sin BgColor → debe emitir \033[49m
	fg := color.RGBA{R: 100, G: 100, B: 100, A: 255}
	bg := color.RGBA{R: 200, G: 200, B: 200, A: 255}
	frm := &ascii.CharFrame{
		Width:  2,
		Height: 1,
		Cells: [][]ascii.Cell{
			{
				{Char: 'A', Color: fg, BgColor: &bg},
				{Char: 'B', Color: fg, BgColor: nil}, // sin bg → debe resetear
			},
		},
	}
	for _, mode := range []ColorMode{ColorMode24Bit, ColorMode256} {
		lines := FormatFrameANSI(frm, mode)
		if !strings.Contains(lines[0], "\033[49m") {
			t.Errorf("mode %s: expected bg-reset escape \\033[49m in %q", mode, lines[0])
		}
	}
}

func TestFormatFrameANSI_RLE_SameColorNotRepeated(t *testing.T) {
	// Dos celdas del mismo color → el escape de color solo debe aparecer una vez
	fg := color.RGBA{R: 255, G: 128, B: 0, A: 255}
	frm := &ascii.CharFrame{
		Width:  2,
		Height: 1,
		Cells: [][]ascii.Cell{
			{
				{Char: 'A', Color: fg},
				{Char: 'B', Color: fg}, // mismo color
			},
		},
	}
	lines := FormatFrameANSI(frm, ColorMode24Bit)
	count := strings.Count(lines[0], "\033[38;2;")
	if count != 1 {
		t.Errorf("expected RLE: fg escape emitted once, got %d times in %q", count, lines[0])
	}
}

func TestRenderLines(t *testing.T) {
	t.Run("escribe líneas correctamente", func(t *testing.T) {
		buf := new(bytes.Buffer)
		lines := []string{"hola", "mundo"}
		if err := RenderLines(buf, lines); err != nil {
			t.Fatalf("RenderLines() error = %v", err)
		}
		got := buf.String()
		if !strings.Contains(got, "hola") || !strings.Contains(got, "mundo") {
			t.Errorf("unexpected output: %q", got)
		}
	})

	t.Run("nil writer devuelve error", func(t *testing.T) {
		if err := RenderLines(nil, []string{"x"}); err == nil {
			t.Error("expected error for nil writer")
		}
	})
}

func TestClearHidShowCursor(t *testing.T) {
	buf := new(bytes.Buffer)
	if err := ClearScreen(buf); err != nil {
		t.Fatalf("ClearScreen() error = %v", err)
	}
	if !strings.Contains(buf.String(), "\033[2J") {
		t.Errorf("ClearScreen did not write expected escape: %q", buf.String())
	}

	buf.Reset()
	if err := HideCursor(buf); err != nil {
		t.Fatalf("HideCursor() error = %v", err)
	}
	if !strings.Contains(buf.String(), "\033[?25l") {
		t.Errorf("HideCursor did not write expected escape: %q", buf.String())
	}

	buf.Reset()
	if err := ShowCursor(buf); err != nil {
		t.Fatalf("ShowCursor() error = %v", err)
	}
	if !strings.Contains(buf.String(), "\033[?25h") {
		t.Errorf("ShowCursor did not write expected escape: %q", buf.String())
	}
}

func TestNewPlaybackState(t *testing.T) {
	ps := NewPlaybackState(ColorMode24Bit, ascii.HDModeNone, "contain")
	if ps.Paused.Load() {
		t.Error("expected Paused=false by default")
	}
	if v, ok := ps.SpeedMult.Load().(float64); !ok || v != 1.0 {
		t.Errorf("SpeedMult = %v, want 1.0", ps.SpeedMult.Load())
	}
	if cm, ok := ps.ColorModeVal.Load().(ColorMode); !ok || cm != ColorMode24Bit {
		t.Errorf("ColorModeVal = %v, want ColorMode24Bit", ps.ColorModeVal.Load())
	}
}

func TestPlayVideo_WithOneFrame(t *testing.T) {
	// Envía un único frame real y luego cierra el canal → PlayVideo debe retornar nil
	fg := color.RGBA{R: 50, G: 100, B: 150, A: 255}
	frm := makeFrame('Z', fg, nil)

	frames := make(chan *ascii.CharFrame, 1)
	frames <- frm
	close(frames)

	cancel := make(chan struct{})
	buf := new(bytes.Buffer)
	opts := PlaybackOptions{FPS: 30, Title: "test"}

	done := make(chan error, 1)
	go func() { done <- PlayVideo(buf, frames, opts, cancel, nil) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PlayVideo() unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PlayVideo() did not return in time")
	}
	// La salida debe contener algo (header TUI, escape codes, etc.)
	if buf.Len() == 0 {
		t.Error("expected non-empty output from PlayVideo")
	}
}

func TestPlayVideo_DefaultFPS(t *testing.T) {
	// FPS <= 0 debe usar 24 por defecto (no debe panic ni colgarse)
	frames := make(chan *ascii.CharFrame)
	close(frames)
	cancel := make(chan struct{})
	buf := new(bytes.Buffer)
	opts := PlaybackOptions{FPS: 0}

	done := make(chan error, 1)
	go func() { done <- PlayVideo(buf, frames, opts, cancel, nil) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PlayVideo() unexpected error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayVideo() timed out with FPS=0")
	}
}

func TestPlayVideo_WithStateSubtitlesAndClockCatchUp(t *testing.T) {
	fg := color.RGBA{R: 120, G: 200, B: 80, A: 255}
	f1 := makeFrame('1', fg, nil)
	f2 := makeFrame('2', fg, nil)
	f3 := makeFrame('3', fg, nil)

	frames := make(chan *ascii.CharFrame, 3)
	frames <- f1
	frames <- f2
	frames <- f3
	close(frames)

	ps := NewPlaybackState(ColorMode24Bit, ascii.HDModeNone, frame.FitModeContain)
	ps.SpeedMult.Store(2.0)

	subs := []subtitle.Entry{
		{
			Start: 1 * time.Second,
			End:   5 * time.Second,
			Text:  "Hola\nMundo",
		},
	}

	buf := new(bytes.Buffer)
	opts := PlaybackOptions{
		FPS:      60,
		Width:    40,
		Duration: 10 * time.Second,
		Title:    "Demo",
		State:    ps,
		Clock:    func() time.Duration { return 2 * time.Second },
	}

	if err := PlayVideo(buf, frames, opts, make(chan struct{}), subs); err != nil {
		t.Fatalf("PlayVideo() unexpected error: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "Demo") {
		t.Errorf("expected title 'Demo' in TUI output")
	}
	if !strings.Contains(out, "00:02 / 00:10") {
		t.Errorf("expected formatted elapsed/duration in TUI output, got %q", out)
	}
	if !strings.Contains(out, "2.00x") {
		t.Errorf("expected speed multiplier 2.00x in TUI output")
	}
	if !strings.Contains(out, "Hola") || !strings.Contains(out, "Mundo") {
		t.Errorf("expected active subtitle lines in TUI output")
	}
	// Catch-up con Clock=2s debe haber descartado f1 y f2 y mostrado el frame '3'
	if !strings.Contains(out, "33") {
		t.Errorf("expected final caught-up frame '33' in TUI output")
	}
}

func TestPlayVideo_CancelWhilePaused(t *testing.T) {
	ps := NewPlaybackState(ColorModeNone, ascii.HDModeNone, frame.FitModeContain)
	ps.Paused.Store(true)

	frames := make(chan *ascii.CharFrame)
	cancel := make(chan struct{})
	buf := new(bytes.Buffer)
	opts := PlaybackOptions{FPS: 30, State: ps}

	done := make(chan error, 1)
	go func() { done <- PlayVideo(buf, frames, opts, cancel, nil) }()

	time.Sleep(60 * time.Millisecond)
	close(cancel)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PlayVideo() unexpected error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlayVideo() did not exit when cancelled while paused")
	}
}

func TestRGBToANSI256_GrayscaleRamp(t *testing.T) {
	if got := RGBToANSI256(128, 128, 128); got < 232 || got > 255 {
		t.Errorf("RGBToANSI256(128,128,128) = %d, want grayscale 232..255", got)
	}
	if got := RGBToANSI256(252, 252, 252); got != 231 {
		t.Errorf("RGBToANSI256(252,252,252) = %d, want 231", got)
	}
}

