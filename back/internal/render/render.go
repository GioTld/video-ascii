package render

import (
	"fmt"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/GioTld/video-ascii/internal/ascii"
	"github.com/GioTld/video-ascii/internal/frame"
	"github.com/GioTld/video-ascii/internal/subtitle"
)

// ColorMode define la modalidad de color ANSI para renderizar artefactos ASCII.
type ColorMode string

const (
	ColorModeNone  ColorMode = "none"
	ColorMode24Bit ColorMode = "24bit"
	ColorMode256   ColorMode = "256"
)

// RampPresets contiene las rampas de caracteres predefinidas ciclables con la tecla R.
var RampPresets = []string{
	" .:-=+*#%@",          // estándar (luz→oscuro)
	" ░▒▓█",               // bloques unicode
	" `^\",:;Il!i~+_-?][}{1)(|/tfjrxnuvczXYUJCLQ0OZmwqpdbkhao*#MW&8%B@$", // densa
	" .oO0@",              // minimalista
}

var (
	ansi6LUT    [256]int
	ansiGrayLUT [256]int
)

func init() {
	for i := 0; i < 256; i++ {
		ansi6LUT[i] = int(math.Round(float64(i) / 255.0 * 5.0))
		if i < 8 {
			ansiGrayLUT[i] = 16
		} else if i > 248 {
			ansiGrayLUT[i] = 231
		} else {
			ansiGrayLUT[i] = 232 + int(math.Round(float64(i-8)/247.0*23.0))
		}
	}
}

// RGBToANSI256 mapea un color RGB (0..255) al codigo de color de 8-bit de la paleta ANSI 256.
func RGBToANSI256(r, g, b uint8) int {
	if r == g && g == b {
		return ansiGrayLUT[r]
	}
	return 16 + (36 * ansi6LUT[r]) + (6 * ansi6LUT[g]) + ansi6LUT[b]
}

func appendColor24BitFg(buf []byte, r, g, b uint8) []byte {
	buf = append(buf, "\033[38;2;"...)
	buf = strconv.AppendUint(buf, uint64(r), 10)
	buf = append(buf, ';')
	buf = strconv.AppendUint(buf, uint64(g), 10)
	buf = append(buf, ';')
	buf = strconv.AppendUint(buf, uint64(b), 10)
	return append(buf, 'm')
}

func appendColor24BitBg(buf []byte, r, g, b uint8) []byte {
	buf = append(buf, "\033[48;2;"...)
	buf = strconv.AppendUint(buf, uint64(r), 10)
	buf = append(buf, ';')
	buf = strconv.AppendUint(buf, uint64(g), 10)
	buf = append(buf, ';')
	buf = strconv.AppendUint(buf, uint64(b), 10)
	return append(buf, 'm')
}

func appendColor256Fg(buf []byte, code int) []byte {
	buf = append(buf, "\033[38;5;"...)
	buf = strconv.AppendInt(buf, int64(code), 10)
	return append(buf, 'm')
}

func appendColor256Bg(buf []byte, code int) []byte {
	buf = append(buf, "\033[48;5;"...)
	buf = strconv.AppendInt(buf, int64(code), 10)
	return append(buf, 'm')
}

func colorAppenders(mode ColorMode) (fg, bg func([]byte, color.RGBA) []byte, ok bool) {
	switch mode {
	case ColorMode24Bit:
		return func(b []byte, c color.RGBA) []byte { return appendColor24BitFg(b, c.R, c.G, c.B) },
			func(b []byte, c color.RGBA) []byte { return appendColor24BitBg(b, c.R, c.G, c.B) }, true
	case ColorMode256:
		return func(b []byte, c color.RGBA) []byte { return appendColor256Fg(b, RGBToANSI256(c.R, c.G, c.B)) },
			func(b []byte, c color.RGBA) []byte { return appendColor256Bg(b, RGBToANSI256(c.R, c.G, c.B)) }, true
	default:
		return nil, nil, false
	}
}

// FormatFrameANSI convierte un CharFrame en lineas de texto aplicando las secuencias de color ANSI especificadas.
// Aplica RLE para evitar emitir secuencias de color duplicadas en celdas consecutivas con el mismo tono.
// Soporta BgColor en Cell para modos HD como HalfBlock.
func FormatFrameANSI(frame *ascii.CharFrame, mode ColorMode) []string {
	if frame == nil || frame.Height == 0 || frame.Width == 0 {
		return nil
	}

	appendFg, appendBg, hasColor := colorAppenders(mode)
	if !hasColor {
		return frame.ToStrings()
	}

	lines := make([]string, frame.Height)
	buf := make([]byte, 0, frame.Width*16)

	for y := 0; y < frame.Height; y++ {
		buf = buf[:0]
		var lastFg, lastBg color.RGBA
		var hasFg, hasBg bool

		for x := 0; x < frame.Width; x++ {
			cell := frame.Cells[y][x]

			if !hasFg || lastFg != cell.Color {
				buf = appendFg(buf, cell.Color)
				lastFg = cell.Color
				hasFg = true
			}
			if cell.BgColor != nil && (!hasBg || lastBg != *cell.BgColor) {
				buf = appendBg(buf, *cell.BgColor)
				lastBg = *cell.BgColor
				hasBg = true
			} else if cell.BgColor == nil && hasBg {
				buf = append(buf, "\033[49m"...)
				hasBg = false
			}
			buf = utf8.AppendRune(buf, cell.Char)
		}

		if hasFg || hasBg {
			buf = append(buf, "\033[0m"...)
		}
		lines[y] = string(buf)
	}
	return lines
}

// RenderImage escribe un CharFrame a un io.Writer aplicando la modalidad de color indicada.
func RenderImage(w io.Writer, frame *ascii.CharFrame, mode ColorMode) error {
	if w == nil {
		return fmt.Errorf("writer cannot be nil")
	}
	if frame == nil {
		return fmt.Errorf("frame cannot be nil")
	}

	lines := FormatFrameANSI(frame, mode)
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write ascii line: %w", err)
		}
	}
	return nil
}

// RenderLines escribe directamente una lista de líneas de texto plano o formateadas a un io.Writer.
func RenderLines(w io.Writer, lines []string) error {
	if w == nil {
		return fmt.Errorf("writer cannot be nil")
	}

	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write ascii line: %w", err)
		}
	}
	return nil
}

// ClearScreen clears the terminal screen and moves cursor to top-left (1,1).
func ClearScreen(w io.Writer) error {
	_, err := fmt.Fprint(w, "\033[2J\033[H")
	return err
}

// HideCursor hides the terminal cursor during video playback.
func HideCursor(w io.Writer) error {
	_, err := fmt.Fprint(w, "\033[?25l")
	return err
}

// ShowCursor restores terminal cursor visibility after playback finishes.
func ShowCursor(w io.Writer) error {
	_, err := fmt.Fprint(w, "\033[?25h")
	return err
}

// PlaybackState agrupa el estado mutable de reproducción accesible concurrentemente
// desde readKeys y PlayVideo.
type PlaybackState struct {
	Paused       atomic.Bool
	SpeedMult    atomic.Value // float64 (0.25–4.0)
	ColorModeVal atomic.Value // ColorMode
	HDModeVal    atomic.Value // ascii.HDMode
	FitModeVal   atomic.Value // frame.FitMode
	RampIdx      atomic.Int32
}

// NewPlaybackState crea un PlaybackState con valores por defecto.
func NewPlaybackState(initialColor ColorMode, initialHD ascii.HDMode, initialFit frame.FitMode) *PlaybackState {
	ps := &PlaybackState{}
	ps.SpeedMult.Store(1.0)
	ps.ColorModeVal.Store(initialColor)
	ps.HDModeVal.Store(initialHD)
	ps.FitModeVal.Store(initialFit)
	ps.RampIdx.Store(0)
	return ps
}

// PlaybackOptions configures terminal video playback parameters.
type PlaybackOptions struct {
	FPS      float64
	Width    int
	Height   int
	Duration time.Duration
	Title    string
	State    *PlaybackState
	Clock    func() time.Duration
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSeconds := int(d.Seconds())
	minutes := totalSeconds / 60
	seconds := totalSeconds % 60
	return fmt.Sprintf("%02d:%02d", minutes, seconds)
}

// PlayVideo plays ASCII video frames to an io.Writer at the target FPS rate.
// Reacts to PlaybackState for speed, color mode and ramp changes in real-time.
// Uses Master Clock function if provided in PlaybackOptions.
func PlayVideo(w io.Writer, frames <-chan *ascii.CharFrame, opts PlaybackOptions, cancel <-chan struct{}, subtitles []subtitle.Entry) error {
	if opts.FPS <= 0 {
		opts.FPS = 24
	}

	if err := HideCursor(w); err != nil {
		return err
	}
	defer ShowCursor(w) //nolint:errcheck

	if err := ClearScreen(w); err != nil {
		return err
	}

	var sb strings.Builder
	playbackStart := time.Now()
	var totalPausedDuration time.Duration
	var framesProcessed uint64

	for {
		pausedDelta, cancelled := waitWhilePaused(opts.State, cancel)
		if cancelled {
			return nil
		}
		totalPausedDuration += pausedDelta

		start := time.Now()
		elapsed := computeElapsed(opts.Clock, start, playbackStart, totalPausedDuration)
		speedMult := resolveSpeedMult(opts.State)
		frameDuration := time.Duration(float64(time.Second) / (opts.FPS * speedMult))

		select {
		case <-cancel:
			return nil
		case frm, ok := <-frames:
			if !ok {
				return nil
			}

			frm = catchUpFrame(frames, frm, opts, speedMult, frameDuration, &framesProcessed)
			framesProcessed++

			colorMode, isPaused := resolveRenderFlags(opts.State)
			lines := FormatFrameANSI(frm, colorMode)
			buildTUIFrame(&sb, lines, opts, elapsed, speedMult, colorMode, isPaused, subtitles)

			if _, err := fmt.Fprint(w, sb.String()); err != nil {
				return fmt.Errorf("write frame: %w", err)
			}

			if !sleepFrameInterval(start, frameDuration, cancel) {
				return nil
			}
		}
	}
}

func waitWhilePaused(state *PlaybackState, cancel <-chan struct{}) (time.Duration, bool) {
	var paused time.Duration
	for state != nil && state.Paused.Load() {
		pauseBegin := time.Now()
		select {
		case <-cancel:
			return paused, true
		case <-time.After(50 * time.Millisecond):
		}
		paused += time.Since(pauseBegin)
	}
	return paused, false
}

func computeElapsed(clock func() time.Duration, now, playbackStart time.Time, paused time.Duration) time.Duration {
	if clock != nil {
		return clock()
	}
	return now.Sub(playbackStart) - paused
}

func resolveSpeedMult(state *PlaybackState) float64 {
	if state == nil {
		return 1.0
	}
	if v, ok := state.SpeedMult.Load().(float64); ok && v > 0 {
		return v
	}
	return 1.0
}

func resolveRenderFlags(state *PlaybackState) (ColorMode, bool) {
	if state == nil {
		return ColorModeNone, false
	}
	colorMode := ColorModeNone
	if cm, ok := state.ColorModeVal.Load().(ColorMode); ok {
		colorMode = cm
	}
	return colorMode, state.Paused.Load()
}

// catchUpFrame descarta fotogramas atrasados respecto al Master Clock para mantener sincronía.
func catchUpFrame(
	frames <-chan *ascii.CharFrame,
	frm *ascii.CharFrame,
	opts PlaybackOptions,
	speedMult float64,
	frameDuration time.Duration,
	framesProcessed *uint64,
) *ascii.CharFrame {
	if opts.Clock == nil {
		return frm
	}
	actualElapsed := opts.Clock()
	for len(frames) > 0 {
		targetElapsed := time.Duration(float64(*framesProcessed) * float64(time.Second) / (opts.FPS * speedMult))
		if actualElapsed <= targetElapsed+frameDuration {
			break
		}
		nextFrm, ok := <-frames
		if !ok {
			break
		}
		frm = nextFrm
		*framesProcessed++
	}
	return frm
}

func buildTUIFrame(
	sb *strings.Builder,
	lines []string,
	opts PlaybackOptions,
	elapsed time.Duration,
	speedMult float64,
	colorMode ColorMode,
	isPaused bool,
	subtitles []subtitle.Entry,
) {
	sb.Reset()
	curRow := 1

	// 1. TUI Header.
	fmt.Fprintf(sb, "\033[%d;1H", curRow)
	curRow++

	statusBadge := "\033[1;32m[PLAYING]\033[0m"
	if isPaused {
		statusBadge = "\033[1;33m[PAUSED]\033[0m"
	}
	timeStr := formatDuration(elapsed)
	if opts.Duration > 0 {
		timeStr += " / " + formatDuration(opts.Duration)
	}
	titleStr := opts.Title
	if titleStr == "" {
		titleStr = "ASCII Video"
	}
	fmt.Fprintf(sb, "%s \033[1m%s\033[0m | %s | %.1f FPS | \033[36m%.2fx\033[0m | \033[35m%s\033[0m\033[K",
		statusBadge, titleStr, timeStr, opts.FPS, speedMult, string(colorMode))

	sepWidth := opts.Width
	if sepWidth <= 0 {
		sepWidth = 80
	}
	sepLine := strings.Repeat("─", sepWidth)

	// Top Separator.
	fmt.Fprintf(sb, "\033[%d;1H\033[90m%s\033[0m\033[K", curRow, sepLine)
	curRow++

	// 2. Video Frame Lines.
	for _, line := range lines {
		fmt.Fprintf(sb, "\033[%d;1H%s\033[K", curRow, line)
		curRow++
	}

	// 3. Subtitles Area.
	if len(subtitles) > 0 {
		curRow = writeSubtitleRows(sb, curRow, sepWidth, subtitle.ActiveAt(subtitles, elapsed))
	}

	// 4. TUI Footer.
	fmt.Fprintf(sb, "\033[%d;1H\033[90m%s\033[0m\033[K", curRow, sepLine)
	curRow++
	fmt.Fprintf(sb, "\033[%d;1H\033[90m[Espacio] Pausa  [←][→] Seek  [+][-] Velocidad  [Z] Zoom  [C] Color  [R] Rampa  [H] HD  [Q] Salir\033[0m\033[K", curRow)
}

func writeSubtitleRows(sb *strings.Builder, curRow, sepWidth int, subText string) int {
	fmt.Fprintf(sb, "\033[%d;1H\033[K", curRow)
	curRow++
	if subText == "" {
		return curRow
	}
	for _, sl := range strings.Split(subText, "\n") {
		padStr := ""
		if pad := (sepWidth - len(sl)) / 2; pad > 0 {
			padStr = strings.Repeat(" ", pad)
		}
		fmt.Fprintf(sb, "\033[%d;1H%s\033[1;97m%s\033[0m\033[K", curRow, padStr, sl)
		curRow++
	}
	return curRow
}

func sleepFrameInterval(start time.Time, frameDuration time.Duration, cancel <-chan struct{}) bool {
	if sleep := frameDuration - time.Since(start); sleep > 0 {
		select {
		case <-time.After(sleep):
		case <-cancel:
			return false
		}
	}
	return true
}
