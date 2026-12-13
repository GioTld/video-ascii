package api

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func createTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	if err := png.Encode(buf, img); err != nil {
		t.Fatalf("failed to encode PNG: %v", err)
	}
	return buf.Bytes()
}

func TestServer_RenderImage(t *testing.T) {
	srv := NewServer()
	pngData := createTestPNG(t, 20, 20)

	t.Run("GET method not allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/render/image", nil)
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
	})

	t.Run("invalid width query param", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=-5", bytes.NewReader(pngData))
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("valid raw image body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10", bytes.NewReader(pngData))
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
		}

		contentType := rec.Header().Get("Content-Type")
		if contentType != "text/plain; charset=utf-8" {
			t.Errorf("got Content-Type %q, want 'text/plain; charset=utf-8'", contentType)
		}

		if rec.Body.Len() == 0 {
			t.Error("response body is empty")
		}
	})

	t.Run("valid multipart form upload", func(t *testing.T) {
		body := new(bytes.Buffer)
		mw := multipart.NewWriter(body)
		fw, err := mw.CreateFormFile("image", "sample.png")
		if err != nil {
			t.Fatalf("failed to create form file: %v", err)
		}
		if _, err := fw.Write(pngData); err != nil {
			t.Fatalf("failed to write png data: %v", err)
		}
		mw.Close()

		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10", body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
		}

		if rec.Body.Len() == 0 {
			t.Error("response body is empty")
		}
	})

	t.Run("valid image body with color=true and custom ramp", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10&color=true&ramp=@#", bytes.NewReader(pngData))
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
		}

		if !bytes.Contains(rec.Body.Bytes(), []byte("\033[38;2;")) {
			t.Errorf("expected 24bit ANSI escape code in body, got %q", rec.Body.String())
		}
	})

	t.Run("valid image with filter parameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10&filter=invert", bytes.NewReader(pngData))
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
		}
		if rec.Body.Len() == 0 {
			t.Error("response body is empty")
		}
	})

	t.Run("invalid filter query param", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10&filter=nonexistent", bytes.NewReader(pngData))
		rec := httptest.NewRecorder()

		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("invalid height query param", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10&height=-1", bytes.NewReader(pngData))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("invalid image body returns 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10", bytes.NewReader([]byte("not an image")))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("multipart without image or file field returns 400", func(t *testing.T) {
		body := new(bytes.Buffer)
		mw := multipart.NewWriter(body)
		mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/render/image?width=10", body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("got status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("hd modes, fit modes and 256 color mode", func(t *testing.T) {
		queries := []string{
			"/render/image?width=10&height=6&hd_mode=half&fit_mode=cover&color=true&color_mode=256",
			"/render/image?width=10&height=6&hd_mode=braille&fit_mode=contain&color=1&color-mode=256",
		}
		for _, q := range queries {
			req := httptest.NewRequest(http.MethodPost, q, bytes.NewReader(pngData))
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: got status %d, want %d: %s", q, rec.Code, http.StatusOK, rec.Body.String())
			}
			if !bytes.Contains(rec.Body.Bytes(), []byte("\033[38;5;")) {
				t.Errorf("%s: expected 256-color escape sequence", q)
			}
		}
	})
}

func TestServer_RenderVideo_ValidationErrors(t *testing.T) {
	srv := NewServer()

	cases := []struct {
		name       string
		method     string
		url        string
		wantStatus int
	}{
		{"wrong method", http.MethodPost, "/render/video?path=a.mp4", http.StatusMethodNotAllowed},
		{"missing id and path", http.MethodGet, "/render/video", http.StatusBadRequest},
		{"unknown upload id", http.MethodGet, "/render/video?id=missing-id", http.StatusNotFound},
		{"non-mp4 extension", http.MethodGet, "/render/video?path=clip.avi", http.StatusBadRequest},
		{"invalid width", http.MethodGet, "/render/video?path=clip.mp4&width=abc", http.StatusBadRequest},
		{"invalid height", http.MethodGet, "/render/video?path=clip.mp4&height=-2", http.StatusBadRequest},
		{"invalid filter", http.MethodGet, "/render/video?path=clip.mp4&filter=bogus", http.StatusBadRequest},
		{"nonexistent mp4 file", http.MethodGet, "/render/video?path=/tmp/no-such-video-12345.mp4", http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.url, nil)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("got status %d, want %d (body: %q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}



