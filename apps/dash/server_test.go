package main

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseCPUStat(t *testing.T) {
	idle, total, err := parseCPUStat("cpu  100 5 50 800 20 3 2 1 40 0\n")
	if err != nil {
		t.Fatal(err)
	}
	if idle != 820 || total != 981 {
		t.Errorf("got idle %d total %d, want 820 981", idle, total)
	}
	if _, _, err := parseCPUStat("cpu0 1 2 3 4 5"); err == nil {
		t.Error("per-core line: want error")
	}
}

func TestParseMeminfo(t *testing.T) {
	in := "MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:   12000000 kB\n"
	total, available, err := parseMeminfo(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if total != 16000000*1024 || available != 12000000*1024 {
		t.Errorf("got %d %d", total, available)
	}
	for name, in := range map[string]string{
		"no fields":       "MemFree: 1 kB\n",
		"no MemAvailable": "MemTotal: 16000000 kB\nMemFree: 1000000 kB\n",
		"no MemTotal":     "MemAvailable: 12000000 kB\n",
		"more than total": "MemTotal: 1 kB\nMemAvailable: 2 kB\n",
	} {
		if _, _, err := parseMeminfo(strings.NewReader(in)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	total, available, err = parseMeminfo(strings.NewReader("MemTotal: 16000000 kB\nMemAvailable: 0 kB\n"))
	if err != nil || total != 16000000*1024 || available != 0 {
		t.Errorf("zero available: got %d %d %v", total, available, err)
	}
}

func TestGPUStat(t *testing.T) {
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	amd := t.TempDir()
	write(filepath.Join(amd, "class/drm/card0/device/gpu_busy_percent"), "42\n")
	if got := (&serverStatus{sysDir: amd}).gpuStat(); got.Label != "GPU" || got.Value != "42%" {
		t.Errorf("amdgpu: got %+v", got)
	}

	intel := t.TempDir()
	write(filepath.Join(intel, "class/drm/card1/gt/gt0/rc6_residency_ms"), "1000\n")
	write(filepath.Join(intel, "class/drm/card1-DP-1/device/gpu_busy_percent"), "99\n")
	if got := (&serverStatus{sysDir: intel}).gpuStat(); got.Label != "GPU awake" || got.Unavailable != "" {
		t.Errorf("i915: got %+v", got)
	}

	if got := (&serverStatus{sysDir: t.TempDir()}).gpuStat(); got.Unavailable == "" {
		t.Errorf("no GPU: got %+v", got)
	}
}

func TestSamplerBusy(t *testing.T) {
	readings := [][2]uint64{{100, 1000}, {130, 1100}, {200, 1300}}
	i := 0
	read := func() (uint64, uint64, error) {
		r := readings[i]
		i++
		return r[0], r[1], nil
	}
	var s sampler
	// No previous reading: measures over a short window (first two readings).
	pct, err := s.busy(read)
	if err != nil || pct != 70 {
		t.Fatalf("first: got %v %v, want 70", pct, err)
	}
	// A recent previous reading: one read, measured since the previous call.
	s.at = time.Now().Add(-5 * time.Second)
	pct, err = s.busy(read)
	if err != nil || pct != 65 {
		t.Fatalf("second: got %v %v, want 65", pct, err)
	}
	if i != 3 {
		t.Errorf("read %d times, want 3", i)
	}
}

const procTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1 0 100 0 0 10 0
   1: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1 0 100 0 0 10 0
   2: 6A514164:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 3 1 0 100 0 0 10 0
   3: 7601A8C0:0016 0201A8C0:C350 01 00000000:00000000 00:00000000 00000000     0        0 4 1 0 100 0 0 10 0
`

const procTCP6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 5 1 0 100 0 0 10 0
   1: 00000000000000000000000001000000:1F91 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 6 1 0 100 0 0 10 0
   2: 0000000000000000FFFF00000100007F:1F92 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 7 1 0 100 0 0 10 0
`

const procUDP = `   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops
  1: 3500007F:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000   977        0 8 2 0 0
  2: 00000000:A2A1 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 9 2 0 0
  3: 7601A8C0:D431 08080808:0035 01 00000000:00000000 00:00000000 00000000  1000        0 10 2 0 0
`

func TestParseSocketsAndGroup(t *testing.T) {
	var all []listenSocket
	for _, f := range []struct{ in, proto string }{{procTCP, "tcp"}, {procTCP6, "tcp"}, {procUDP, "udp"}} {
		got, err := parseSockets(strings.NewReader(f.in), f.proto)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, got...)
	}
	local, network := groupPorts(all)

	want := func(ports []ListenPort) string {
		var b strings.Builder
		for _, p := range ports {
			b.WriteString(p.Name + " [" + p.Addrs + "] ")
		}
		return b.String()
	}
	if got, w := want(local), "53/udp [udp on 127.0.0.53] 8080 [tcp on 127.0.0.1] 8081 [tcp on ::1] 8082 [tcp on 127.0.0.1] "; got != w {
		t.Errorf("local:\n got %s\nwant %s", got, w)
	}
	if got, w := want(network), "22 [tcp on 0.0.0.0, ::] 443 [tcp on 100.65.81.106] 41633/udp [udp on 0.0.0.0] "; got != w {
		t.Errorf("network:\n got %s\nwant %s", got, w)
	}
}

func TestHasTailnetAddr(t *testing.T) {
	for _, c := range []struct {
		name, in string
		want     bool
	}{
		{"assigned", "fe80000000000000aa5a473cf4e0c5c6 04 40 20 80 tailscale0\nfd7a115ca1e0000000000000f30151db 04 80 00 80 tailscale0\n", true},
		{"link-local only", "fe80000000000000aa5a473cf4e0c5c6 04 40 20 80 tailscale0\n", false},
		{"tailnet range on another interface", "fd7a115ca1e0000000000000f30151db 03 80 00 80 wlan0\n", false},
		{"no tailscale interface", "00000000000000000000000000000001 01 80 10 80 lo\n", false},
	} {
		got, err := hasTailnetAddr(strings.NewReader(c.in))
		if err != nil || got != c.want {
			t.Errorf("%s: got %v %v, want %v", c.name, got, err, c.want)
		}
	}
}

func TestInternetStat(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	ln.Close()

	ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	s := &serverStatus{probes: []string{closed, ln.Addr().String()}}
	if got := s.internetStat(context.Background()); got.Color != "green" || !strings.HasPrefix(got.Value, "online") {
		t.Errorf("one probe up: got %+v", got)
	}
	s.probes = []string{closed}
	if got := s.internetStat(context.Background()); got.Color != "red" || got.Value != "offline" {
		t.Errorf("all probes down: got %+v", got)
	}
}

func TestServerHandlersUnavailable(t *testing.T) {
	empty := t.TempDir()
	s := &serverStatus{procDir: empty, sysDir: empty, hostNetDir: empty, diskPath: filepath.Join(empty, "missing")}

	for _, path := range []string{"/server/usage", "/server/disk", "/server/network"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		switch path {
		case "/server/usage":
			s.handleUsage(rec, req)
		case "/server/disk":
			s.handleDisk(rec, req)
		case "/server/network":
			s.handleNetwork(rec, req)
		}
		body := rec.Body.String()
		if rec.Code != 200 {
			t.Errorf("%s: status %d", path, rec.Code)
		}
		wantUnavailable := map[string]int{"/server/usage": 3, "/server/disk": 1, "/server/network": 2}[path]
		if n := strings.Count(body, ">unavailable<"); n != wantUnavailable {
			t.Errorf("%s: %d unavailable rows, want %d\n%s", path, n, wantUnavailable, body)
		}
		if strings.Contains(body, "Bound doesn") || strings.Contains(body, "Local-only") {
			t.Errorf("%s: shows port lists without data\n%s", path, body)
		}
	}
}

func TestServerHandlersHostNet(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"tcp":      procTCP,
		"udp":      procUDP,
		"if_inet6": "fd7a115ca1e0000000000000f30151db 04 80 00 80 tailscale0\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &serverStatus{hostNetDir: dir}
	rec := httptest.NewRecorder()
	s.handleNetwork(rec, httptest.NewRequest("GET", "/server/network", nil))
	body := rec.Body.String()
	for _, want := range []string{"Tailscale IPv6</dt>", ">assigned</dd>", "Local-only ports", `title="tcp on 127.0.0.1">8080<`, `title="tcp on 0.0.0.0">22<`, "Bound doesn"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
}
