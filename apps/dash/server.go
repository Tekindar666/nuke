package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	gib          = 1 << 30
	sampleWindow = 250 * time.Millisecond
	hostNetHelp  = "can't read the host's network tables (HOST_NET, see README)"
)

var tailnetPrefix = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// serverStatus reads the host's state on request. Nothing runs in the background:
// the page polls while it's open and samplers keep only the previous counter reading.
type serverStatus struct {
	procDir    string
	sysDir     string
	hostNetDir string
	diskPath   string
	probes     []string
	cpu        sampler
	gpu        sampler
}

func newServerStatus(hostNetDir, diskPath string) *serverStatus {
	if hostNetDir == "" {
		hostNetDir = "/proc/net"
	}
	if diskPath == "" {
		diskPath = "/"
	}
	return &serverStatus{
		procDir:    "/proc",
		sysDir:     "/sys",
		hostNetDir: hostNetDir,
		diskPath:   diskPath,
		probes:     []string{"1.1.1.1:443", "8.8.8.8:443"},
	}
}

// ServerStat is one row. Unavailable holds the reason when the value couldn't be read.
type ServerStat struct {
	Label       string
	Value       string
	Note        string
	Color       string
	Unavailable string
}

type ListenPort struct {
	Name  string
	Addrs string
}

type ServerNetwork struct {
	Stats            []ServerStat
	Local            []ListenPort
	Network          []ListenPort
	PortsUnavailable string
}

func (s *serverStatus) handleUsage(w http.ResponseWriter, r *http.Request) {
	writeServer(w, "server-stats", []ServerStat{s.cpuStat(), s.gpuStat(), s.ramStat()})
}

func (s *serverStatus) handleDisk(w http.ResponseWriter, r *http.Request) {
	writeServer(w, "server-stats", []ServerStat{s.diskStat()})
}

func (s *serverStatus) handleNetwork(w http.ResponseWriter, r *http.Request) {
	view := ServerNetwork{Stats: []ServerStat{s.internetStat(r.Context()), s.tailscaleStat()}}
	local, network, err := s.listenPorts()
	if err != nil {
		view.PortsUnavailable = hostNetHelp
	}
	view.Local, view.Network = local, network
	writeServer(w, "server-network", view)
}

func writeServer(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := templates.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("server: render %s: %v", name, err)
	}
}

// sampler turns ever-growing idle/total counters into a busy percentage.
type sampler struct {
	mu    sync.Mutex
	idle  uint64
	total uint64
	at    time.Time
}

// busy measures since the previous call when that was recent (the page polls every 5s),
// otherwise over a short window.
func (s *sampler) busy(read func() (idle, total uint64, err error)) (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prevIdle, prevTotal := s.idle, s.total
	if age := time.Since(s.at); age < sampleWindow || age > time.Minute {
		var err error
		if prevIdle, prevTotal, err = read(); err != nil {
			return 0, err
		}
		time.Sleep(sampleWindow)
	}
	idle, total, err := read()
	if err != nil {
		return 0, err
	}
	s.idle, s.total, s.at = idle, total, time.Now()

	if total <= prevTotal || idle < prevIdle {
		return 0, errors.New("counters went backwards")
	}
	dIdle, dTotal := float64(idle-prevIdle), float64(total-prevTotal)
	return max(0, 100*(dTotal-dIdle)/dTotal), nil
}

func (s *serverStatus) cpuStat() ServerStat {
	stat := ServerStat{Label: "CPU", Note: "all cores, from /proc/stat"}
	pct, err := s.cpu.busy(func() (uint64, uint64, error) {
		f, err := os.Open(filepath.Join(s.procDir, "stat"))
		if err != nil {
			return 0, 0, err
		}
		defer f.Close()
		line, err := bufio.NewReader(f).ReadString('\n')
		if err != nil {
			return 0, 0, err
		}
		return parseCPUStat(line)
	})
	if err != nil {
		stat.Unavailable = "can't read /proc/stat"
		return stat
	}
	stat.Value = fmt.Sprintf("%.0f%%", pct)
	return stat
}

// parseCPUStat reads the aggregate "cpu" line of /proc/stat.
func parseCPUStat(line string) (idle, total uint64, err error) {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, fmt.Errorf("unexpected cpu line %q", line)
	}
	// user nice system idle iowait irq softirq steal. Guest time is already part of user and nice.
	for i, f := range fields[1:min(len(fields), 9)] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		total += v
		if i == 3 || i == 4 {
			idle += v
		}
	}
	return idle, total, nil
}

func (s *serverStatus) gpuStat() ServerStat {
	stat := ServerStat{Label: "GPU"}
	cards, _ := filepath.Glob(filepath.Join(s.sysDir, "class/drm/card*"))
	for _, card := range cards {
		if strings.Contains(filepath.Base(card), "-") {
			continue
		}
		if v, err := readUint(filepath.Join(card, "device/gpu_busy_percent")); err == nil {
			stat.Value = fmt.Sprintf("%d%%", v)
			stat.Note = "amdgpu busy percent"
			return stat
		}
		// i915 has no utilization file. Time spent outside the RC6 sleep state is the closest passive signal.
		for _, name := range []string{"gt/gt0/rc6_residency_ms", "power/rc6_residency_ms"} {
			path := filepath.Join(card, name)
			if _, err := os.Stat(path); err != nil {
				continue
			}
			pct, err := s.gpu.busy(func() (uint64, uint64, error) {
				rc6, err := readUint(path)
				return rc6, uint64(time.Now().UnixMilli()), err
			})
			if err != nil {
				stat.Unavailable = "can't read the GPU's RC6 counter"
				return stat
			}
			stat.Label = "GPU awake"
			stat.Value = fmt.Sprintf("%.0f%%", pct)
			stat.Note = "Intel GPU: share of time outside RC6 sleep, not utilization"
			return stat
		}
	}
	stat.Unavailable = "no GPU with a readable usage counter (amdgpu or Intel i915)"
	return stat
}

func readUint(path string) (uint64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

func (s *serverStatus) ramStat() ServerStat {
	stat := ServerStat{Label: "RAM", Note: "used = total − available, from /proc/meminfo"}
	f, err := os.Open(filepath.Join(s.procDir, "meminfo"))
	if err != nil {
		stat.Unavailable = "can't read /proc/meminfo"
		return stat
	}
	defer f.Close()
	total, available, err := parseMeminfo(f)
	if err != nil {
		stat.Unavailable = "can't parse /proc/meminfo"
		return stat
	}
	stat.Value = usedOf(total-available, total)
	return stat
}

// parseMeminfo returns MemTotal and MemAvailable in bytes.
func parseMeminfo(r io.Reader) (total, available uint64, err error) {
	var hasTotal, hasAvailable bool
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok || (key != "MemTotal" && key != "MemAvailable") {
			continue
		}
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
		if err != nil {
			return 0, 0, err
		}
		if key == "MemTotal" {
			total, hasTotal = kb*1024, true
		} else {
			available, hasAvailable = kb*1024, true
		}
	}
	if err := sc.Err(); err != nil {
		return 0, 0, err
	}
	if !hasTotal || !hasAvailable {
		return 0, 0, errors.New("missing MemTotal or MemAvailable")
	}
	if total == 0 || available > total {
		return 0, 0, errors.New("inconsistent MemTotal and MemAvailable")
	}
	return total, available, nil
}

func usedOf(used, total uint64) string {
	return fmt.Sprintf("%.1f / %.1f GiB", float64(used)/gib, float64(total)/gib)
}

func (s *serverStatus) diskStat() ServerStat {
	stat := ServerStat{Label: "Disk", Note: "filesystem holding " + s.diskPath}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(s.diskPath, &fs); err != nil || fs.Blocks == 0 {
		stat.Unavailable = "can't stat " + s.diskPath
		return stat
	}
	bsize := uint64(fs.Bsize)
	used := (fs.Blocks - fs.Bfree) * bsize
	// Like df: the share of the space ordinary users can fill, without the root reserve.
	usable := used + fs.Bavail*bsize
	stat.Value = usedOf(used, fs.Blocks*bsize)
	stat.Note += fmt.Sprintf(", %.0f%% full", 100*float64(used)/float64(usable))
	return stat
}

func (s *serverStatus) internetStat(ctx context.Context) ServerStat {
	stat := ServerStat{Label: "Internet"}
	d := net.Dialer{Timeout: 2 * time.Second}
	for _, addr := range s.probes {
		start := time.Now()
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			continue
		}
		rtt := time.Since(start)
		conn.Close()
		stat.Value = fmt.Sprintf("online · %d ms", rtt.Milliseconds())
		stat.Color = "green"
		stat.Note = "TCP connect time to " + addr
		return stat
	}
	stat.Value = "offline"
	stat.Color = "red"
	stat.Note = "can't connect to " + strings.Join(s.probes, " or ")
	return stat
}

func (s *serverStatus) tailscaleStat() ServerStat {
	stat := ServerStat{Label: "Tailscale IPv6"}
	f, err := os.Open(filepath.Join(s.hostNetDir, "if_inet6"))
	if err != nil {
		stat.Unavailable = hostNetHelp
		return stat
	}
	defer f.Close()
	assigned, err := hasTailnetAddr(f)
	switch {
	case err != nil:
		stat.Unavailable = "can't parse if_inet6"
	case assigned:
		stat.Value, stat.Color = "assigned", "green"
		stat.Note = "a tailscale interface has a tailnet IPv6 address. Says nothing about reaching peers or the control server."
	default:
		stat.Value = "none"
		stat.Note = "no tailnet IPv6 address on a tailscale interface"
	}
	return stat
}

// hasTailnetAddr reads /proc/net/if_inet6 and reports whether a tailscale interface
// has an address in the tailnet range.
func hasTailnetAddr(r io.Reader) (bool, error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 6 {
			continue
		}
		raw, err := hex.DecodeString(f[0])
		if err != nil {
			return false, err
		}
		ip, ok := netip.AddrFromSlice(raw)
		if ok && tailnetPrefix.Contains(ip) && strings.HasPrefix(f[5], "tailscale") {
			return true, nil
		}
	}
	return false, sc.Err()
}

type listenSocket struct {
	proto string
	addr  netip.Addr
	port  uint16
}

// listenPorts splits the host's listening sockets into loopback-only and the rest.
func (s *serverStatus) listenPorts() (local, network []ListenPort, err error) {
	var sockets []listenSocket
	for _, file := range []struct {
		name, proto string
		optional    bool
	}{
		{"tcp", "tcp", false},
		{"udp", "udp", false},
		// Missing when the host kernel has IPv6 disabled.
		{"tcp6", "tcp", true},
		{"udp6", "udp", true},
	} {
		f, err := os.Open(filepath.Join(s.hostNetDir, file.name))
		if err != nil {
			if file.optional && errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}
		found, err := parseSockets(f, file.proto)
		f.Close()
		if err != nil {
			return nil, nil, err
		}
		sockets = append(sockets, found...)
	}
	local, network = groupPorts(sockets)
	return local, network, nil
}

// parseSockets reads /proc/net/{tcp,udp}[6] and keeps listening TCP and unconnected UDP sockets.
func parseSockets(r io.Reader, proto string) ([]listenSocket, error) {
	var sockets []listenSocket
	sc := bufio.NewScanner(r)
	sc.Scan()
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		local, remote, state := f[1], f[2], f[3]
		listening := (proto == "tcp" && state == "0A") ||
			(proto == "udp" && state == "07" && strings.HasSuffix(remote, ":0000"))
		if !listening {
			continue
		}
		addr, port, err := parseHexAddr(local)
		if err != nil {
			return nil, err
		}
		sockets = append(sockets, listenSocket{proto, addr, port})
	}
	return sockets, sc.Err()
}

// parseHexAddr decodes "0100007F:1F90". The kernel prints each 32-bit word of the
// address in host byte order, which is little-endian on every machine dash runs on.
func parseHexAddr(s string) (netip.Addr, uint16, error) {
	host, portHex, ok := strings.Cut(s, ":")
	if !ok {
		return netip.Addr{}, 0, fmt.Errorf("bad socket address %q", s)
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	raw, err := hex.DecodeString(host)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.Addr{}, 0, fmt.Errorf("bad socket address %q", s)
	}
	for i := 0; i < len(raw); i += 4 {
		slices.Reverse(raw[i : i+4])
	}
	addr, _ := netip.AddrFromSlice(raw)
	return addr.Unmap(), uint16(port), nil
}

func groupPorts(sockets []listenSocket) (local, network []ListenPort) {
	type key struct {
		proto string
		port  uint16
		local bool
	}
	addrs := map[key][]string{}
	for _, s := range sockets {
		k := key{s.proto, s.port, s.addr.IsLoopback()}
		if a := s.addr.String(); !slices.Contains(addrs[k], a) {
			addrs[k] = append(addrs[k], a)
		}
	}
	keys := make([]key, 0, len(addrs))
	for k := range addrs {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(cmp.Compare(a.port, b.port), cmp.Compare(a.proto, b.proto))
	})
	for _, k := range keys {
		name := strconv.Itoa(int(k.port))
		if k.proto == "udp" {
			name += "/udp"
		}
		p := ListenPort{Name: name, Addrs: k.proto + " on " + strings.Join(addrs[k], ", ")}
		if k.local {
			local = append(local, p)
		} else {
			network = append(network, p)
		}
	}
	return local, network
}
