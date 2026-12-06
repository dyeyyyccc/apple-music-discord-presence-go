package discord

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Discord's local IPC protocol: each frame is a little-endian uint32 opcode,
// a little-endian uint32 payload length, then that many bytes of JSON.
const (
	opHandshake uint32 = 0
	opFrame     uint32 = 1
	opClose     uint32 = 2
	opPing      uint32 = 3
	opPong      uint32 = 4

	maxFrameBytes = 1 << 20
	// IOTimeout bounds the handshake and every request/response exchange.
	IOTimeout = 5 * time.Second
)

// Conn is a logged-in connection to Discord.
type Conn interface {
	SetActivity(a Activity) error
	ClearActivity() error
	Close() error
}

// Dialer opens and logs in a new connection.
type Dialer func() (Conn, error)

// SocketPaths lists where the Discord client may be listening, most likely
// first. getenv is injected for tests.
func SocketPaths(getenv func(string) string) []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(d string) {
		if d != "" && !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	for _, k := range []string{"XDG_RUNTIME_DIR", "TMPDIR", "TMP", "TEMP"} {
		add(getenv(k))
	}
	if runtime.GOOS == "darwin" && getenv("TMPDIR") == "" {
		// A launchd agent may start without TMPDIR; ask for the per-user dir.
		if out, err := exec.Command("getconf", "DARWIN_USER_TEMP_DIR").Output(); err == nil {
			add(strings.TrimSpace(string(out)))
		}
	}
	add("/tmp")
	var paths []string
	for _, d := range dirs {
		for i := 0; i < 10; i++ {
			paths = append(paths, filepath.Join(d, fmt.Sprintf("discord-ipc-%d", i)))
		}
	}
	return paths
}

// IPCDialer returns a Dialer that connects to the first reachable socket and
// performs the handshake for clientID.
func IPCDialer(clientID string, paths func() []string) Dialer {
	return func() (Conn, error) {
		var lastErr error = errors.New("no Discord IPC socket found; is the Discord desktop app running?")
		for _, p := range paths() {
			nc, err := net.DialTimeout("unix", p, time.Second)
			if err != nil {
				continue
			}
			c := &ipcConn{nc: nc, pid: os.Getpid()}
			if err := c.handshake(clientID); err != nil {
				nc.Close()
				lastErr = err
				continue
			}
			return c, nil
		}
		return nil, lastErr
	}
}

type ipcConn struct {
	nc  net.Conn
	pid int
}

func (c *ipcConn) writeFrame(op uint32, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	buf := make([]byte, 8+len(body))
	binary.LittleEndian.PutUint32(buf[0:4], op)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(body)))
	copy(buf[8:], body)
	_, err = c.nc.Write(buf)
	return err
}

func (c *ipcConn) readFrame() (uint32, []byte, error) {
	var head [8]byte
	if _, err := io.ReadFull(c.nc, head[:]); err != nil {
		return 0, nil, err
	}
	op := binary.LittleEndian.Uint32(head[0:4])
	n := binary.LittleEndian.Uint32(head[4:8])
	if n > maxFrameBytes {
		return 0, nil, fmt.Errorf("discord sent an oversized frame (%d bytes)", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.nc, body); err != nil {
		return 0, nil, err
	}
	return op, body, nil
}

type message struct {
	Cmd   string `json:"cmd"`
	Evt   string `json:"evt"`
	Nonce string `json:"nonce"`
	Data  struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"data"`
	// A close frame carries code and message at the top level.
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// await reads frames until accept says one is the answer, replying to pings
// on the way.
func (c *ipcConn) await(accept func(message) (bool, error)) error {
	for {
		op, body, err := c.readFrame()
		if err != nil {
			return err
		}
		switch op {
		case opPing:
			if err := c.writeFrame(opPong, json.RawMessage(body)); err != nil {
				return err
			}
		case opClose:
			var m message
			_ = json.Unmarshal(body, &m)
			return fmt.Errorf("discord closed the connection: %s (code %d)", m.Message, m.Code)
		case opFrame:
			var m message
			if err := json.Unmarshal(body, &m); err != nil {
				return fmt.Errorf("discord sent unreadable JSON: %w", err)
			}
			done, err := accept(m)
			if done || err != nil {
				return err
			}
		}
	}
}

func (c *ipcConn) handshake(clientID string) error {
	_ = c.nc.SetDeadline(time.Now().Add(IOTimeout))
	defer c.nc.SetDeadline(time.Time{})
	hello := map[string]any{"v": 1, "client_id": clientID}
	if err := c.writeFrame(opHandshake, hello); err != nil {
		return err
	}
	return c.await(func(m message) (bool, error) {
		if m.Evt == "ERROR" {
			return true, fmt.Errorf("discord rejected the handshake: %s (code %d)", m.Data.Message, m.Data.Code)
		}
		return m.Evt == "READY", nil
	})
}

type timestamps struct {
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`
}

type assets struct {
	LargeImage string `json:"large_image,omitempty"`
	LargeText  string `json:"large_text,omitempty"`
	SmallText  string `json:"small_text,omitempty"`
}

type wireActivity struct {
	Type       int         `json:"type"`
	Details    string      `json:"details,omitempty"`
	State      string      `json:"state,omitempty"`
	Timestamps *timestamps `json:"timestamps,omitempty"`
	Assets     *assets     `json:"assets,omitempty"`
}

func toWire(a Activity) wireActivity {
	w := wireActivity{Type: a.Type, Details: a.Details, State: a.State}
	if a.StartTimestamp != 0 || a.EndTimestamp != 0 {
		w.Timestamps = &timestamps{Start: a.StartTimestamp, End: a.EndTimestamp}
	}
	if as := (assets{LargeImage: a.LargeImageKey, LargeText: a.LargeImageText, SmallText: a.SmallImageText}); as != (assets{}) {
		w.Assets = &as
	}
	return w
}

// request sends SET_ACTIVITY and waits for Discord's reply to that nonce.
func (c *ipcConn) request(activity *wireActivity) error {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	nonce := hex.EncodeToString(raw[:])
	args := map[string]any{"pid": c.pid}
	if activity != nil {
		args["activity"] = activity
	}
	_ = c.nc.SetDeadline(time.Now().Add(IOTimeout))
	defer c.nc.SetDeadline(time.Time{})
	req := map[string]any{"cmd": "SET_ACTIVITY", "args": args, "nonce": nonce}
	if err := c.writeFrame(opFrame, req); err != nil {
		return err
	}
	return c.await(func(m message) (bool, error) {
		if m.Nonce != nonce {
			return false, nil
		}
		if m.Evt == "ERROR" {
			return true, fmt.Errorf("discord rejected the activity: %s (code %d)", m.Data.Message, m.Data.Code)
		}
		return true, nil
	})
}

func (c *ipcConn) SetActivity(a Activity) error {
	w := toWire(a)
	return c.request(&w)
}

// ClearActivity sends SET_ACTIVITY with no activity, which removes it.
func (c *ipcConn) ClearActivity() error { return c.request(nil) }

func (c *ipcConn) Close() error { return c.nc.Close() }
