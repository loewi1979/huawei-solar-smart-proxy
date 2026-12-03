package main

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The first TCP session accepts a request and lets it time out. The next
// answers on a fresh session, as a dongle would after recovering.
func TestPollDiagnosticsTrackTimeoutAndRecovery(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for i := 0; i < 2; i++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
			var request [12]byte
			if _, err := io.ReadFull(conn, request[:]); err == nil {
				if i == 0 {
					_, _ = io.Copy(io.Discard, conn)
				} else {
					time.Sleep(5 * time.Millisecond)
					sendReadResponse(conn, binary.BigEndian.Uint16(request[:2]), request[6], 3, []byte{0, 1, 0, 2})
					_, _ = io.Copy(io.Discard, conn)
				}
			}
			conn.Close()
		}
	}()
	cfg := testConfig(t)
	cfg.Inverter.Port = listener.Addr().(*net.TCPAddr).Port
	cfg.Inverter.WaitAfterConnectMs = 30
	cfg.RegisterGroups = cfg.RegisterGroups[:1]
	cache := testCache(t)
	client, err := NewInverterClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	reader := NewReader(cfg, client, cache)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		reader.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	deadline := time.Now().Add(4 * time.Second)
	for {
		stat := reader.CadenceStats(time.Now())[0]
		if !stat.LastSuccess.IsZero() {
			d := stat.Diagnostics
			if d.Attempts != 2 || d.Timeouts != 1 || d.Responses != 1 ||
				d.Connections != 2 || d.LastConnect < 30*time.Millisecond ||
				d.MedianResponse < 5*time.Millisecond || d.MedianWait >= time.Second {
				t.Fatalf("expected one timeout followed by a measured response: %+v", d)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no successful poll after timeout: %+v", stat)
		}
		time.Sleep(5 * time.Millisecond)
	}
	web := NewWebServer(cfg, cache)
	web.SetReader(reader)
	response := httptest.NewRecorder()
	web.handleIndex(response, httptest.NewRequest("GET", "/", nil))
	for _, label := range []string{"Polling diagnostics", "Wait median", "Last reconnect", "Device response median", "Timeouts / attempts"} {
		if response.Code != 200 || !strings.Contains(response.Body.String(), label) {
			t.Fatalf("dashboard response %d missing %q", response.Code, label)
		}
	}
}
