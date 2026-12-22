package obs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestOBSConcurrentConnect(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx := r.Context()
		_ = writeEnvelope(ctx, conn, opHello, map[string]any{"rpcVersion": 1})
		if env, err := readEnvelope(ctx, conn); err != nil || env.Op != opIdentify {
			return
		}
		_ = writeEnvelope(ctx, conn, opIdentified, map[string]int{"negotiatedRpcVersion": 1})
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	cli := NewClient(ClientConfig{
		URL:          "ws" + strings.TrimPrefix(srv.URL, "http"),
		PingInterval: 200 * time.Millisecond,
		PongTimeout:  200 * time.Millisecond,
	})
	defer cli.Close()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = cli.Connect(context.Background())
		}()
	}
	wg.Wait()

	if !cli.State().Connected {
		t.Fatal("expected OBS client connected after serialized concurrent Connect calls")
	}
}
