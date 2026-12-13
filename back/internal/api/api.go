package api

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/GioTld/video-ascii/internal/ascii"
	"github.com/GioTld/video-ascii/internal/decode"
	"github.com/GioTld/video-ascii/internal/filter"
	"github.com/GioTld/video-ascii/internal/frame"
	"github.com/GioTld/video-ascii/internal/render"
)

// Server encapsulates HTTP handler routing for the ASCII renderer API.
type Server struct {
	mux *http.ServeMux
}

// NewServer creates and wires a new API Server instance.
func NewServer() *Server {
	s := &Server{
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

// ServeHTTP implements http.Handler and adds CORS headers for browser clients.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("/render/image", s.handleRenderImage)
	s.mux.HandleFunc("/render/video", s.handleRenderVideo)
	s.mux.HandleFunc("/upload/video", s.handleUploadVideo)
}

type renderParams struct {
	width     int
	height    int
	colorMode render.ColorMode
	hdMode    ascii.HDMode
	fitMode   frame.FitMode
	filterFn  filter.Func
	conv      *ascii.Converter
}

func parseRenderParams(r *http.Request) (renderParams, int, string) {
	width := parseIntParam(r, "width", 80)
	if width <= 0 {
		return renderParams{}, http.StatusBadRequest, "invalid width parameter"
	}
	height := parseIntParam(r, "height", 0)
	if height < 0 {
		return renderParams{}, http.StatusBadRequest, "invalid height parameter"
	}
	filterFn, err := filter.Parse(r.URL.Query().Get("filter"))
	if err != nil {
		return renderParams{}, http.StatusBadRequest, fmt.Sprintf("invalid filter parameter: %v", err)
	}
	conv, err := ascii.NewConverter(r.URL.Query().Get("ramp"))
	if err != nil {
		return renderParams{}, http.StatusInternalServerError, fmt.Sprintf("failed to initialize ascii converter: %v", err)
	}
	return renderParams{
		width:     width,
		height:    height,
		colorMode: parseColorModeParam(r),
		hdMode:    parseHDModeParam(r),
		fitMode:   parseFitModeParam(r),
		filterFn:  filterFn,
		conv:      conv,
	}, 0, ""
}

// handleRenderImage decodes a POSTed image and responds with plain or ANSI ASCII art.
func (s *Server) handleRenderImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	params, errStatus, errMsg := parseRenderParams(r)
	if errStatus != 0 {
		http.Error(w, errMsg, errStatus)
		return
	}

	reader, cleanup, err := imageReaderFromRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if cleanup != nil {
		defer cleanup()
	}

	frm, err := decode.DecodeImage(reader)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to decode image: %v", err), http.StatusBadRequest)
		return
	}

	resized, err := resizeForRender(frm, params.width, params.height, params.hdMode, params.fitMode)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to resize image: %v", err), http.StatusBadRequest)
		return
	}
	if params.filterFn != nil {
		resized = params.filterFn(resized)
	}

	charFrame, err := params.conv.ConvertFrameHD(resized, params.hdMode)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to convert frame to ascii: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if err := render.RenderImage(w, charFrame, params.colorMode); err != nil {
		http.Error(w, fmt.Sprintf("failed to render output: %v", err), http.StatusInternalServerError)
		return
	}
}

func resolveVideoSource(r *http.Request) (string, int, string) {
	var videoPath string
	if id := r.URL.Query().Get("id"); id != "" {
		p, ok := store.get(id)
		if !ok {
			return "", http.StatusNotFound, "upload not found or expired"
		}
		videoPath = p
	} else {
		videoPath = r.URL.Query().Get("path")
		if videoPath == "" {
			return "", http.StatusBadRequest, "missing 'id' or 'path' query parameter"
		}
	}

	if strings.ToLower(filepath.Ext(videoPath)) != ".mp4" {
		return "", http.StatusBadRequest, "only .mp4 files are supported"
	}
	return videoPath, 0, ""
}

// handleRenderVideo acepta la ruta de un MP4 por query param y responde con
// Server-Sent Events: un evento por fotograma con el arte ASCII como dato.
// El cliente puede interrumpir la conexión para detener la extracción.
func (s *Server) handleRenderVideo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	videoPath, errStatus, errMsg := resolveVideoSource(r)
	if errStatus != 0 {
		http.Error(w, errMsg, errStatus)
		return
	}

	params, errStatus, errMsg := parseRenderParams(r)
	if errStatus != 0 {
		http.Error(w, errMsg, errStatus)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	meta, err := decode.ProbeVideo(videoPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to probe video: %v", err), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Video-FPS", strconv.FormatFloat(meta.FPS, 'f', 3, 64))

	cancel := make(chan struct{})
	go func() {
		<-r.Context().Done()
		close(cancel)
	}()

	decodeW, decodeH := computeDecodeBounds(params.width, params.height, params.hdMode, meta)
	rawFrames, _ := decode.DecodeVideoScaled(videoPath, decodeW, decodeH, cancel)
	streamVideoFrames(w, flusher, r, rawFrames, params, meta.FPS)
}

func computeDecodeBounds(width, height int, hdMode ascii.HDMode, meta decode.VideoMeta) (int, int) {
	_, wScale, hScale := hdGridScale(hdMode)
	decodeWidth := width * wScale
	decodeHeight := height * hScale
	if decodeHeight == 0 {
		decodeHeight = meta.Height
	}
	return min(meta.Width, decodeWidth*4), min(meta.Height, decodeHeight*4)
}

func streamVideoFrames(
	w io.Writer,
	flusher http.Flusher,
	r *http.Request,
	rawFrames <-chan *frame.Frame,
	params renderParams,
	fps float64,
) {
	frameDuration := time.Duration(float64(time.Second) / fps)
	var streamStart time.Time
	var frameIndex int64

	for rawFrame := range rawFrames {
		if r.Context().Err() != nil {
			return
		}
		var deadline time.Time
		if !streamStart.IsZero() {
			deadline = streamStart.Add(time.Duration(frameIndex) * frameDuration)
			frameIndex++
			if !time.Now().Before(deadline.Add(frameDuration)) {
				continue
			}
		}

		lines, ok := renderVideoFrame(rawFrame, params)
		if !ok {
			continue
		}

		if streamStart.IsZero() {
			streamStart = time.Now()
			frameIndex = 1
		} else if !waitFrameDeadline(r, deadline, frameDuration) {
			return
		}

		writeSSEFrame(w, flusher, lines)
	}
}

func renderVideoFrame(rawFrame *frame.Frame, params renderParams) ([]string, bool) {
	resized, err := resizeForRender(rawFrame, params.width, params.height, params.hdMode, params.fitMode)
	if err != nil {
		return nil, false
	}
	if params.filterFn != nil {
		resized = params.filterFn(resized)
	}
	charFrame, err := params.conv.ConvertFrameHD(resized, params.hdMode)
	if err != nil {
		return nil, false
	}
	return render.FormatFrameANSI(charFrame, params.colorMode), true
}

func waitFrameDeadline(r *http.Request, deadline time.Time, frameDuration time.Duration) bool {
	if !time.Now().Before(deadline.Add(frameDuration)) {
		return true
	}
	if wait := time.Until(deadline); wait > 0 {
		select {
		case <-time.After(wait):
		case <-r.Context().Done():
			return false
		}
	}
	return true
}

func writeSSEFrame(w io.Writer, flusher http.Flusher, lines []string) {
	// Formato SSE: "data: <línea>\n" por cada línea, separado por "\n\n".
	fmt.Fprint(w, "event: frame\n")
	for _, line := range lines {
		fmt.Fprintf(w, "data: %s\n", line)
	}
	fmt.Fprint(w, "\n")
	flusher.Flush()
}

func hdGridScale(hdMode ascii.HDMode) (fontRatio float64, widthScale, heightScale int) {
	switch hdMode {
	case ascii.HDModeHalfBlock:
		return 1.0, 1, 2
	case ascii.HDModeBraille:
		return 2.0, 2, 4
	default:
		return 0.5, 1, 1
	}
}

func parseColorModeParam(r *http.Request) render.ColorMode {
	colorStr := r.URL.Query().Get("color")
	if colorStr == "true" || colorStr == "1" {
		modeStr := strings.ToLower(r.URL.Query().Get("color_mode"))
		if modeStr == "" {
			modeStr = strings.ToLower(r.URL.Query().Get("color-mode"))
		}
		if modeStr == "256" {
			return render.ColorMode256
		}
		return render.ColorMode24Bit
	}
	return render.ColorModeNone
}

func parseHDModeParam(r *http.Request) ascii.HDMode {
	switch r.URL.Query().Get("hd_mode") {
	case string(ascii.HDModeHalfBlock):
		return ascii.HDModeHalfBlock
	case string(ascii.HDModeBraille):
		return ascii.HDModeBraille
	default:
		return ascii.HDModeNone
	}
}

func parseFitModeParam(r *http.Request) frame.FitMode {
	if r.URL.Query().Get("fit_mode") == string(frame.FitModeCover) {
		return frame.FitModeCover
	}
	return frame.FitModeContain
}

func resizeForRender(src *frame.Frame, width, height int, hdMode ascii.HDMode, fitMode frame.FitMode) (*frame.ResizedFrame, error) {
	fontRatio, wScale, hScale := hdGridScale(hdMode)
	width *= wScale
	height *= hScale
	if height == 0 {
		return src.Resize(width, 0, fontRatio)
	}

	targetW, targetH := computeFittedDimensions(src.Width, src.Height, width, height, fontRatio, fitMode)
	resized, err := src.Resize(targetW, targetH, fontRatio)
	if err != nil {
		return nil, err
	}
	if fitMode == frame.FitModeCover {
		return resized.Crop((targetW-width)/2, (targetH-height)/2, width, height), nil
	}
	return resized, nil
}

func computeFittedDimensions(srcW, srcH, width, height int, fontRatio float64, fitMode frame.FitMode) (int, int) {
	sourceAspect := float64(srcH) / float64(srcW) * fontRatio
	targetAspect := float64(height) / float64(width)
	var targetW, targetH int
	if fitMode == frame.FitModeCover {
		if sourceAspect > targetAspect {
			targetW = width
			targetH = int(math.Ceil(float64(width) * sourceAspect))
		} else {
			targetH = height
			targetW = int(math.Ceil(float64(height) / sourceAspect))
		}
	} else if sourceAspect > targetAspect {
		targetH = height
		targetW = int(math.Floor(float64(height) / sourceAspect))
	} else {
		targetW = width
		targetH = int(math.Floor(float64(width) * sourceAspect))
	}
	return max(targetW, 1), max(targetH, 1)
}

// parseIntParam lee un parámetro entero de la query string; si falta o es
// inválido devuelve el valor por defecto.
func parseIntParam(r *http.Request, key string, def int) int {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return -1 // inválido; el caller decide qué hacer
	}
	return v
}

// imageReaderFromRequest extrae un io.Reader con la imagen desde el cuerpo
// de la petición: primero intenta multipart form, luego cuerpo raw.
func imageReaderFromRequest(r *http.Request) (io.Reader, func(), error) {
	if err := r.ParseMultipartForm(10 << 20); err == nil && r.MultipartForm != nil {
		file, _, err := r.FormFile("image")
		if err != nil {
			file, _, err = r.FormFile("file")
		}
		if err != nil {
			return nil, nil, fmt.Errorf("missing 'image' or 'file' form field")
		}
		return file, func() { file.Close() }, nil
	}
	return r.Body, nil, nil
}
