package mirror

import (
	"context"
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
	display := r.URL.Query().Get("display")

	const boundary = "cyberdeckframe"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")

	waitFrame, release := defaultBroadcaster.Subscribe(p, display, maxW, quality, fps)
	defer release()

	rc := http.NewResponseController(w)
	var lastSeq uint64
	wroteFrame := false
	for {
		waitCtx := r.Context()
		var cancelFirst context.CancelFunc
		if !wroteFrame && waitCtx.Err() != nil {
			waitCtx, cancelFirst = context.WithTimeout(context.Background(), mjpegWriteDeadline)
		}
		frame, ok := waitFrame(waitCtx, lastSeq)
		if cancelFirst != nil {
			cancelFirst()
		}
		if !ok {
			return
		}
		lastSeq = frame.seq
		if frame.err != nil {
			if !wroteFrame {
				http.Error(w, frame.err.Error(), http.StatusServiceUnavailable)
			}
			return
		}
		jpg := frame.jpg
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
	}
}
