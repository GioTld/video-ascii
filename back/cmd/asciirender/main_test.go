package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/GioTld/video-ascii/internal/ascii"
	"github.com/GioTld/video-ascii/internal/frame"
	"github.com/GioTld/video-ascii/internal/render"
)

func TestGetHDMultiplier(t *testing.T) {
	cases := []struct {
		mode      ascii.HDMode
		wantRatio float64
		wantRes   int
	}{
		{ascii.HDModeNone, 0.5, 4},
		{ascii.HDModeHalfBlock, 1.0, 4},
		{ascii.HDModeBraille, 2.0, 4},
	}

	for _, tc := range cases {
		ratio, res := getHDMultiplier(tc.mode)
		if ratio != tc.wantRatio || res != tc.wantRes {
			t.Errorf("getHDMultiplier(%q) = (%v, %d), want (%v, %d)",
				tc.mode, ratio, res, tc.wantRatio, tc.wantRes)
		}
	}
}

func TestCalcScaledDimensions(t *testing.T) {
	t.Run("contain landscape fits width", func(t *testing.T) {
		w, h, cx, cy := calcScaledDimensions(100, 50, 80, 40, 0.5, frame.FitModeContain)
		if w != 80 || h != 20 || cx != 0 || cy != 0 {
			t.Errorf("got (%d,%d,%d,%d), want (80,20,0,0)", w, h, cx, cy)
		}
	})

	t.Run("contain portrait fits height", func(t *testing.T) {
		w, h, cx, cy := calcScaledDimensions(50, 200, 80, 20, 0.5, frame.FitModeContain)
		if h != 20 || w != 10 || cx != 0 || cy != 0 {
			t.Errorf("got (%d,%d,%d,%d), want (10,20,0,0)", w, h, cx, cy)
		}
	})

	t.Run("cover landscape crops horizontally", func(t *testing.T) {
		w, h, cx, cy := calcScaledDimensions(200, 50, 40, 20, 0.5, frame.FitModeCover)
		if h != 20 || w <= 40 || cx <= 0 || cy != 0 {
			t.Errorf("got (%d,%d,%d,%d), expected w>40, h=20, cx>0, cy=0", w, h, cx, cy)
		}
	})

	t.Run("cover tall crops vertically", func(t *testing.T) {
		w, h, cx, cy := calcScaledDimensions(50, 200, 40, 20, 0.5, frame.FitModeCover)
		if w != 40 || h <= 20 || cy <= 0 || cx != 0 {
			t.Errorf("got (%d,%d,%d,%d), expected w=40, h>20, cy>0, cx=0", w, h, cx, cy)
		}
	})

	t.Run("non-positive input returns max bounds", func(t *testing.T) {
		w, h, cx, cy := calcScaledDimensions(0, 10, 80, 24, 0.5, frame.FitModeContain)
		if w != 80 || h != 24 || cx != 0 || cy != 0 {
			t.Errorf("got (%d,%d,%d,%d), want (80,24,0,0)", w, h, cx, cy)
		}
	})
}

func TestParseFilters(t *testing.T) {
	fn, err := parseFilters("invert")
	if err != nil || fn == nil {
		t.Fatalf("parseFilters(invert) = (%v, %v), want non-nil func and nil err", fn, err)
	}
	if _, err := parseFilters("unknown_filter"); err == nil {
		t.Error("expected error for unknown filter")
	}
}

func TestRunImage_ToOutputFile(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in.png")
	outPath := filepath.Join(dir, "out.txt")

	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	f, err := os.Create(inPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	if err := runImage(inPath, 8, 4, "", outPath, render.ColorModeNone, ascii.HDModeNone, frame.FitModeContain, nil); err != nil {
		t.Fatalf("runImage() error = %v", err)
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("failed to read output file: %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty rendered ASCII output file")
	}
}
