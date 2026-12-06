package discord

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDiscord is a minimal stand-in for the Discord client's IPC endpoint.
type fakeDiscord struct {
	t        *testing.T
	path     string
	requests chan map[string]any // every frame the client sent, decoded
	reject   bool                // answer SET_ACTIVITY with an ERROR event
	pingOnce bool                // send a ping before the first reply
}

func startFakeDiscord(t *testing.T) *fakeDiscord {
	t.Helper()
	// Unix socket paths are length-limited, so avoid t.TempDir's long names.
	dir, err := os.MkdirTemp("", "dipc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeDiscord{t: t, path: filepath.Join(dir, "discord-ipc-0"), requests: make(chan map[string]any, 16)}
	ln, err := net.Listen("unix", f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func writeRaw(c net.Conn, op uint32, v any) {
	body, _ := json.Marshal(v)
	head := make([]byte, 8)
	binary.LittleEndian.PutUint32(head[0:4], op)
	binary.LittleEndian.PutUint32(head[4:8], uint32(len(body)))
	c.Write(append(head, body...))
}

func (f *fakeDiscord) serve(c net.Conn) {
	defer c.Close()
	for {
		var head [8]byte
		if _, err := io.ReadFull(c, head[:]); err != nil {
			return
		}
		op := binary.LittleEndian.Uint32(head[0:4])
		body := make([]byte, binary.LittleEndian.Uint32(head[4:8]))
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		var msg map[string]any
		json.Unmarshal(body, &msg)
		msg["_op"] = float64(op)
		f.requests <- msg
		switch op {
		case opHandshake:
			if msg["client_id"] == "bad" {
				writeRaw(c, opClose, map[string]any{"code": 4000, "message": "Invalid Client ID"})
				return
			}
			writeRaw(c, opFrame, map[string]any{"cmd": "DISPATCH", "evt": "READY", "data": map[string]any{"v": 1}})
		case opFrame:
			if f.pingOnce {
				f.pingOnce = false
				writeRaw(c, opPing, map[string]any{"n": 1})
			}
			// An unrelated event first: the client must match on the nonce.
			writeRaw(c, opFrame, map[string]any{"cmd": "DISPATCH", "evt": "NOISE", "nonce": nil})
			if f.reject {
				writeRaw(c, opFrame, map[string]any{"cmd": "SET_ACTIVITY", "evt": "ERROR", "nonce": msg["nonce"],
					"data": map[string]any{"code": 4002, "message": "bad activity"}})
			} else {
				writeRaw(c, opFrame, map[string]any{"cmd": "SET_ACTIVITY", "evt": nil, "nonce": msg["nonce"]})
			}
		}
	}
}

func (f *fakeDiscord) dial(clientID string) (Conn, error) {
	return IPCDialer(clientID, func() []string { return []string{f.path + ".missing", f.path} })()
}

func TestIPCHandshakeAndSetActivity(t *testing.T) {
	f := startFakeDiscord(t)
	f.pingOnce = true
	conn, err := f.dial("123")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	hello := <-f.requests
	if hello["_op"] != float64(opHandshake) || hello["v"] != float64(1) || hello["client_id"] != "123" {
		t.Fatalf("handshake was %v", hello)
	}

	err = conn.SetActivity(Activity{
		Type: 2, Details: "Song", State: "Artist", LargeImageKey: "https://art", LargeImageText: "Album",
		StartTimestamp: 1000, EndTimestamp: 5000,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := <-f.requests
	args := req["args"].(map[string]any)
	if req["cmd"] != "SET_ACTIVITY" || req["nonce"] == "" || args["pid"] != float64(os.Getpid()) {
		t.Fatalf("request was %v", req)
	}
	got, _ := json.Marshal(args["activity"])
	want := `{"assets":{"large_image":"https://art","large_text":"Album"},"details":"Song","state":"Artist","timestamps":{"end":5000,"start":1000},"type":2}`
	if string(got) != want {
		t.Fatalf("activity on the wire:\n got %s\nwant %s", got, want)
	}
	if pong := <-f.requests; pong["_op"] != float64(opPong) || pong["n"] != float64(1) {
		t.Fatalf("expected a pong echoing the ping, got %v", pong)
	}
}

func TestIPCOmitsEmptyOptionalFields(t *testing.T) {
	f := startFakeDiscord(t)
	conn, err := f.dial("123")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	<-f.requests
	if err := conn.SetActivity(Activity{Type: 2, Details: "Song", State: "Artist"}); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal((<-f.requests)["args"].(map[string]any)["activity"])
	if string(got) != `{"details":"Song","state":"Artist","type":2}` {
		t.Fatalf("got %s", got)
	}
}

func TestIPCClearSendsNoActivity(t *testing.T) {
	f := startFakeDiscord(t)
	conn, err := f.dial("123")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	<-f.requests
	if err := conn.ClearActivity(); err != nil {
		t.Fatal(err)
	}
	args := (<-f.requests)["args"].(map[string]any)
	if _, has := args["activity"]; has || args["pid"] != float64(os.Getpid()) {
		t.Fatalf("args were %v", args)
	}
}

func TestIPCSurfacesDiscordErrors(t *testing.T) {
	f := startFakeDiscord(t)
	if _, err := f.dial("bad"); err == nil || !strings.Contains(err.Error(), "Invalid Client ID") {
		t.Fatalf("handshake rejection: got %v", err)
	}
	f.reject = true
	conn, err := f.dial("123")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetActivity(Activity{Type: 2}); err == nil || !strings.Contains(err.Error(), "bad activity") {
		t.Fatalf("activity rejection: got %v", err)
	}
}

func TestIPCReportsAMissingDiscord(t *testing.T) {
	_, err := IPCDialer("123", func() []string { return []string{"/nonexistent/discord-ipc-0"} })()
	if err == nil || !strings.Contains(err.Error(), "is the Discord desktop app running") {
		t.Fatalf("got %v", err)
	}
}

func TestIPCFailsWhenDiscordGoesAway(t *testing.T) {
	f := startFakeDiscord(t)
	conn, err := f.dial("123")
	if err != nil {
		t.Fatal(err)
	}
	conn.(*ipcConn).nc.Close() // simulate the peer vanishing
	if err := conn.SetActivity(Activity{Type: 2}); err == nil {
		t.Fatal("want an error from a dead connection")
	}
}

func TestSocketPathsOrder(t *testing.T) {
	env := map[string]string{"XDG_RUNTIME_DIR": "/run/user/1", "TMPDIR": "/var/tmp/x/"}
	paths := SocketPaths(func(k string) string { return env[k] })
	if paths[0] != "/run/user/1/discord-ipc-0" || paths[9] != "/run/user/1/discord-ipc-9" ||
		paths[10] != "/var/tmp/x/discord-ipc-0" || paths[len(paths)-1] != "/tmp/discord-ipc-9" {
		t.Fatalf("got %v", paths)
	}
}
