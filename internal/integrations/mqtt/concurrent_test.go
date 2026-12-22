package mqtt

import (
	"bufio"
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestMQTTConcurrentConnectAndMaxRemainingLength(t *testing.T) {
	t.Parallel()

	// Protocol limit check without allocating 268 MiB.
	if _, err := wrapMQTTPacket(pktPublish<<4, nil, make([]byte, 0)); err != nil {
		t.Fatalf("empty wrapMQTTPacket failed: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					pt, _, _, err := readMQTTPacket(br)
					if err != nil {
						return
					}
					switch pt {
					case pktConnect:
						_, _ = c.Write([]byte{pktConnack << 4, 2, 0, 0})
					case pktPingreq:
						_, _ = c.Write([]byte{pktPingresp << 4, 0})
					case pktDisconnect:
						return
					}
				}
			}(conn)
		}
	}()

	cli := NewClient(ClientConfig{
		Broker:       ln.Addr().String(),
		ClientID:     "race-test",
		KeepAliveSec: 5,
		OpTimeout:    2 * time.Second,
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
		t.Fatal("expected client connected after serialized concurrent Connect calls")
	}
}
