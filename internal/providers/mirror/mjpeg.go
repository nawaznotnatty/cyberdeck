package mirror

import (
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const (
	maxMJPEGViewers    = 8
	mjpegWriteDeadline = 5 * time.Second
)

var activeMJPEGViewers atomic.Int32

// StreamMJPEG serves an adaptive multipart/x-mixed-replace MJPEG stream over HTTP for modern and legacy browsers.
func StreamMJPEG(p providers.MirrorProvider, w http.ResponseWriter, r *http.Request) {
	if p == nil {
		http.Error(w, "mirror unavailable", http.StatusNotImplemented)
		return
	}
	cropRect, err := ParseCropParam(r.URL.Query().Get("crop"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	if activeMJPEGViewers.Add(1) > maxMJPEGViewers {
		activeMJPEGViewers.Add(-1)
		http.Error(w, "too many concurrent mirror viewers", http.StatusServiceUnavailable)
		return
	}
	defer activeMJPEGViewers.Add(-1)

	maxW, _ := strconv.Atoi(r.URL.Query().Get("w"))
	if maxW <= 0 || maxW > 1920 {
		maxW = 800
	}
	quality, _ := strconv.Atoi(r.URL.Query().Get("q"))
	if quality <= 0 || quality > 90 {
		quality = 55
	}
	fps, _ := strconv.Atoi(r.URL.Query().Get("fps"))
	if fps <= 0 || fps > 15 {
		fps = 5
	}

	const boundary = "cyberdeckframe"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")

	interval := time.Second / time.Duration(fps)
	rc := http.NewResponseController(w)
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	wroteFrame := false
	for {
		jpg, err := p.CaptureJPEG(r.Context(), maxW, quality)
		if err != nil {
			if !wroteFrame {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
			}
			return
		}
		if cropRect.W > 0 && cropRect.H > 0 {
			cropped, cropErr := CropJPEG(jpg, cropRect, quality)
			if cropErr != nil {
				if !wroteFrame {
					http.Error(w, cropErr.Error(), http.StatusBadRequest)
				}
				return
			}
			jpg = cropped
		}
		_ = rc.SetWriteDeadline(time.Now().Add(mjpegWriteDeadline))
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(jpg)); err != nil {
			return
		}
		if _, err := w.Write(jpg); err != nil {
			return
		}
		if _, err := w.Write([]byte("\r\n")); err != nil {
			return
		}
		wroteFrame = true
		flusher.Flush()

		if r.Context().Err() != nil {
			return
		}
		if timer == nil {
			timer = time.NewTimer(interval)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(interval)
		}
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
		}
	}
}
