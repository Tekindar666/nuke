package main

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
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

func TestTempStats(t *testing.T) {
	dir := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(dir, "class/hwmon", path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("hwmon0/name", "nvme\n")
	write("hwmon0/temp1_label", "Package id 0\n")
	write("hwmon0/temp1_input", "99000\n")
	write("hwmon3/name", "macsmc_hwmon\n")
	write("hwmon3/temp11_label", "CPU Gfx Core Absolute Cooked Temperature PECI (TCGC)\n")
	write("hwmon3/temp11_input", "51000\n")
	write("hwmon3/temp23_label", "Memory Proximity Temperature (TM0P)\n")
	write("hwmon4/name", "coretemp\n")
	write("hwmon4/temp1_label", "Package id 0\n")
	write("hwmon4/temp1_input", "54000\n")

	got := (&serverStatus{sysDir: dir}).tempStats()
	if got[0].Value != "54 °C" {
		t.Errorf("CPU: got %+v", got[0])
	}
	if got[1].Value != "51 °C" {
		t.Errorf("GPU: got %+v", got[1])
	}
	if got[2].Unavailable == "" {
		t.Errorf("RAM without input: got %+v", got[2])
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

func testSockets(t *testing.T) []listenSocket {
	t.Helper()
	var all []listenSocket
	for _, f := range []struct{ in, proto string }{{procTCP, "tcp"}, {procTCP6, "tcp"}, {procUDP, "udp"}} {
		got, err := parseSockets(strings.NewReader(f.in), f.proto)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, got...)
	}
	return all
}

func describe(rows []PortRow) string {
	var b strings.Builder
	for _, p := range rows {
		kind := "network"
		if p.Local {
			kind = "local"
		}
		fmt.Fprintf(&b, "%d/%s %s [%s] ", p.Port, p.Proto, kind, p.AddrList())
	}
	return b.String()
}

func TestParseSocketsAndGroup(t *testing.T) {
	got := describe(groupPorts(testSockets(t)))
	want := "22/tcp network [0.0.0.0, ::] 53/udp local [127.0.0.53] 443/tcp network [100.65.81.106] " +
		"8080/tcp local [127.0.0.1] 8081/tcp local [::1] 8082/tcp local [127.0.0.1] 41633/udp network [0.0.0.0] "
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestGroupPortsSortsNumerically(t *testing.T) {
	addr := func(s string) netip.Addr { return netip.MustParseAddr(s) }
	got := describe(groupPorts([]listenSocket{
		{"udp", addr("0.0.0.0"), 9000},
		{"tcp", addr("0.0.0.0"), 10000},
		{"tcp", addr("0.0.0.0"), 9000},
		{"tcp", addr("127.0.0.1"), 9000},
		{"tcp", addr("0.0.0.0"), 80},
		{"tcp", addr("::"), 80},
		{"tcp", addr("0.0.0.0"), 80},
	}))
	want := "80/tcp network [0.0.0.0, ::] 9000/tcp local [127.0.0.1] 9000/tcp network [0.0.0.0] " +
		"9000/udp network [0.0.0.0] 10000/tcp network [0.0.0.0] "
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestFilterPorts(t *testing.T) {
	rows := groupPorts(testSockets(t))
	for _, c := range []struct {
		filter string
		want   int
	}{{"all", 7}, {"local", 4}, {"network", 3}} {
		filters, kept := filterPorts(rows, c.filter)
		if len(kept) != c.want {
			t.Errorf("%s: kept %d rows, want %d", c.filter, len(kept), c.want)
		}
		for _, p := range kept {
			if (c.filter == "local" && !p.Local) || (c.filter == "network" && p.Local) {
				t.Errorf("%s: kept %+v", c.filter, p)
			}
		}
		counts := fmt.Sprint(filters)
		if want := fmt.Sprintf("[{all All 7 %v} {local Local 4 %v} {network Network 3 %v}]",
			c.filter == "all", c.filter == "local", c.filter == "network"); counts != want {
			t.Errorf("%s: filters %s, want %s", c.filter, counts, want)
		}
	}
}

func TestServiceName(t *testing.T) {
	addr := func(s string) netip.Addr { return netip.MustParseAddr(s) }
	bindings := publishedBindings([]dockerContainer{
		testContainer("/web", "0.0.0.0", 80, "tcp", "::", 80, "tcp", "", 8080, "tcp"),
		testContainer("/dns", "127.0.0.1", 53, "udp"),
		testContainer("/a", "0.0.0.0", 9000, "tcp"),
		testContainer("/b", "0.0.0.0", 9000, "tcp"),
		testContainer("/half", "0.0.0.0", 7000, "tcp"),
	})
	for _, c := range []struct {
		name string
		row  PortRow
		want string
	}{
		{"every address published", PortRow{Port: 80, Proto: "tcp", Addrs: []netip.Addr{addr("0.0.0.0"), addr("::")}}, "web"},
		{"subset of the published addresses", PortRow{Port: 80, Proto: "tcp", Addrs: []netip.Addr{addr("::")}}, "web"},
		{"udp", PortRow{Port: 53, Proto: "udp", Local: true, Addrs: []netip.Addr{addr("127.0.0.1")}}, "dns"},
		{"other protocol", PortRow{Port: 53, Proto: "tcp", Local: true, Addrs: []netip.Addr{addr("127.0.0.1")}}, ""},
		{"other address", PortRow{Port: 53, Proto: "udp", Addrs: []netip.Addr{addr("0.0.0.0")}}, ""},
		{"unpublished container port", PortRow{Port: 8080, Proto: "tcp", Addrs: []netip.Addr{addr("0.0.0.0")}}, ""},
		{"two containers", PortRow{Port: 9000, Proto: "tcp", Addrs: []netip.Addr{addr("0.0.0.0")}}, ""},
		{"an address no container publishes", PortRow{Port: 7000, Proto: "tcp", Addrs: []netip.Addr{addr("0.0.0.0"), addr("::")}}, ""},
		{"no bindings", PortRow{Port: 22, Proto: "tcp", Addrs: []netip.Addr{addr("0.0.0.0")}}, ""},
	} {
		if got := serviceName(c.row, bindings); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := serviceName(PortRow{Port: 80, Proto: "tcp", Addrs: []netip.Addr{addr("0.0.0.0")}}, nil); got != "" {
		t.Errorf("Docker unavailable: got %q", got)
	}
}

// testContainer builds a container with published ports given as ip, port, proto triples.
func testContainer(name string, ports ...any) dockerContainer {
	c := dockerContainer{Names: []string{name}}
	for i := 0; i+2 < len(ports); i += 3 {
		c.Ports = append(c.Ports, dockerPort{ports[i].(string), uint16(ports[i+1].(int)), ports[i+2].(string)})
	}
	return c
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

	for path, handler := range map[string]http.HandlerFunc{
		"/server/usage":   s.handleUsage,
		"/server/disk":    s.handleDisk,
		"/server/temps":   s.handleTemps,
		"/server/network": s.handleNetwork,
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("GET", path, nil))
		body := rec.Body.String()
		if rec.Code != 200 {
			t.Errorf("%s: status %d", path, rec.Code)
		}
		wantUnavailable := map[string]int{"/server/usage": 3, "/server/temps": 3, "/server/disk": 1, "/server/network": 1}[path]
		if n := strings.Count(body, ">unavailable<"); n != wantUnavailable {
			t.Errorf("%s: %d unavailable rows, want %d\n%s", path, n, wantUnavailable, body)
		}
		if strings.Contains(body, `class="bar"`) {
			t.Errorf("%s: usage bar without data\n%s", path, body)
		}
	}

	rec := httptest.NewRecorder()
	s.handlePorts(rec, httptest.NewRequest("GET", "/server/ports?filter=local&expanded=1", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Unavailable: "+template.HTMLEscapeString(hostNetHelp)) || strings.Contains(body, "<table") {
		t.Errorf("ports: status %d\n%s", rec.Code, body)
	}
	if !strings.Contains(body, `hx-get="/server/ports?filter=local&amp;expanded=1"`) {
		t.Errorf("ports: unavailable fragment drops the filter or expansion\n%s", body)
	}
}

func TestUsageBar(t *testing.T) {
	var b strings.Builder
	stat := ServerStat{Label: "CPU", Value: "42%"}
	stat.setUsage(42.25)
	if err := templates.ExecuteTemplate(&b, "server-stats", []ServerStat{stat}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `<dd class="bar" aria-hidden="true"><span style="--usage: 42.2%"></span></dd>`) {
		t.Errorf("missing bar in\n%s", b.String())
	}
	stat.setUsage(140)
	if stat.Usage != 100 {
		t.Errorf("usage over 100%%: got %v", stat.Usage)
	}
}

func TestServerHandlersHostNet(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"tcp":      procTCP,
		"tcp6":     procTCP6,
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
	if body := rec.Body.String(); !strings.Contains(body, "Tailscale IPv6</dt>") || !strings.Contains(body, ">assigned</dd>") {
		t.Errorf("network:\n%s", body)
	}

	s.bindings = func() ([]portBinding, error) {
		return publishedBindings([]dockerContainer{testContainer("/proxy", "100.65.81.106", 443, "tcp")}), nil
	}
	ports := func(query string) string {
		rec := httptest.NewRecorder()
		s.handlePorts(rec, httptest.NewRequest("GET", "/server/ports"+query, nil))
		if rec.Code != 200 {
			t.Errorf("%s: status %d", query, rec.Code)
		}
		return rec.Body.String()
	}
	rows := func(body string) int { return strings.Count(body, "<tr>") - 1 }

	body := ports("")
	for _, want := range []string{
		`hx-get="/server/ports?filter=all"`,
		`id="ports-filter-all" aria-pressed="true"`,
		`>All <span class="count">7</span>`, `>Local <span class="count">4</span>`, `>Network <span class="count">3</span>`,
		`<td>53 <span class="proto">UDP</span></td>`,
		`<td>proxy</td>`,
		`<span title="tcp on 0.0.0.0, ::">Network</span>`,
		`<span title="tcp on 127.0.0.1">Local</span>`,
		`>Show all 7</button>`, `aria-expanded="false"`,
		"Bound doesn",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("default: missing %q in\n%s", want, body)
		}
	}
	if n := rows(body); n != portsPreview {
		t.Errorf("default: %d rows, want %d", n, portsPreview)
	}
	if strings.Contains(body, "41633") || strings.Contains(body, "Docker unavailable") {
		t.Errorf("default: shows the 7th row or a Docker warning\n%s", body)
	}

	body = ports("?expanded=1")
	if n := rows(body); n != 7 || !strings.Contains(body, ">Show less</button>") ||
		!strings.Contains(body, `hx-get="/server/ports?filter=all&amp;expanded=1"`) ||
		!strings.Contains(body, `id="ports-filter-local" aria-pressed="false"
            hx-get="/server/ports?filter=local&amp;expanded=1"`) {
		t.Errorf("expanded: %d rows\n%s", n, body)
	}

	body = ports("?filter=network")
	if n := rows(body); n != 3 || strings.Contains(body, ">Local</span>") || strings.Contains(body, "ports-toggle") ||
		!strings.Contains(body, `hx-get="/server/ports?filter=network"`) ||
		!strings.Contains(body, `id="ports-filter-network" aria-pressed="true"`) {
		t.Errorf("network filter: %d rows\n%s", n, body)
	}

	if body = ports("?filter=bogus"); !strings.Contains(body, `hx-get="/server/ports?filter=all"`) {
		t.Errorf("unknown filter: want all\n%s", body)
	}

	s.bindings = func() ([]portBinding, error) { return nil, errors.New("no socket") }
	body = ports("")
	if !strings.Contains(body, "Docker unavailable") || strings.Contains(body, "<td>proxy</td>") || rows(body) != portsPreview {
		t.Errorf("Docker unavailable:\n%s", body)
	}
}
