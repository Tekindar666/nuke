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
	bindings   func() ([]portBinding, error)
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
		bindings:   fetchBindings,
	}
}

// ServerStat is one row. Unavailable holds the reason when the value couldn't be read.
// HasUsage adds a bar filled to Usage percent.
type ServerStat struct {
	Label       string
	Value       string
	Note        string
	Color       string
	Unavailable string
	Usage       float64
	HasUsage    bool
}

func (s *ServerStat) setUsage(pct float64) {
	s.Usage, s.HasUsage = min(max(pct, 0), 100), true
}

// PortRow is one listening port: a protocol and port, bound to loopback only (Local) or not.
// Service is the container that publishes it, empty when unknown or ambiguous.
type PortRow struct {
	Port    uint16
	Proto   string
	Local   bool
	Addrs   []netip.Addr
	Service string
}

func (p PortRow) AddrList() string {
	addrs := make([]string, len(p.Addrs))
	for i, a := range p.Addrs {
		addrs[i] = a.String()
	}
	return strings.Join(addrs, ", ")
}

const portsPreview = 6

type PortFilter struct {
	Name   string
	Label  string
	Count  int
	Active bool
}

type ServerPorts struct {
	Filter            string
	Expanded          bool
	Filters           []PortFilter
	Rows              []PortRow
	Matching          int
	Collapsible       bool
	Unavailable       string
	DockerUnavailable bool
}

func (s *serverStatus) handleUsage(w http.ResponseWriter, r *http.Request) {
	writeServer(w, "server-stats", []ServerStat{s.cpuStat(), s.gpuStat(), s.ramStat()})
}

func (s *serverStatus) handleTemps(w http.ResponseWriter, r *http.Request) {
	writeServer(w, "server-stats", s.tempStats())
}

func (s *serverStatus) handleDisk(w http.ResponseWriter, r *http.Request) {
	writeServer(w, "server-stats", []ServerStat{s.diskStat()})
}

func (s *serverStatus) handleNetwork(w http.ResponseWriter, r *http.Request) {
	writeServer(w, "server-stats", []ServerStat{s.internetStat(r.Context()), s.tailscaleStat()})
}

// handlePorts renders the ports table. The filter and expansion live in the query, and the
// fragment polls its own URL, so both survive refreshes.
func (s *serverStatus) handlePorts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := q.Get("filter")
	if filter != "local" && filter != "network" {
		filter = "all"
	}
	view := ServerPorts{Filter: filter, Expanded: q.Get("expanded") == "1"}

	rows, err := s.listenPorts()
	if err != nil {
		view.Unavailable = hostNetHelp
		writeServer(w, "server-ports", view)
		return
	}
	var bindings []portBinding
	if s.bindings == nil {
		view.DockerUnavailable = true
	} else if bindings, err = s.bindings(); err != nil {
		log.Printf("server: ports: %v", err)
		view.DockerUnavailable = true
	}
	for i := range rows {
		rows[i].Service = serviceName(rows[i], bindings)
	}
	view.Filters, view.Rows = filterPorts(rows, filter)
	view.Matching = len(view.Rows)
	view.Collapsible = view.Matching > portsPreview
	if !view.Expanded && len(view.Rows) > portsPreview {
		view.Rows = view.Rows[:portsPreview]
	}
	writeServer(w, "server-ports", view)
}

// filterPorts returns the filter pills with their counts and the rows the filter keeps.
func filterPorts(rows []PortRow, filter string) ([]PortFilter, []PortRow) {
	var local, network []PortRow
	for _, p := range rows {
		if p.Local {
			local = append(local, p)
		} else {
			network = append(network, p)
		}
	}
	filters := []PortFilter{
		{"all", "All", len(rows), filter == "all"},
		{"local", "Local", len(local), filter == "local"},
		{"network", "Network", len(network), filter == "network"},
	}
	switch filter {
	case "local":
		return filters, local
	case "network":
		return filters, network
	}
	return filters, rows
}

// serviceName names a port only when every address it's bound on is published by
// the same container. No match, or more than one container, gives "".
func serviceName(row PortRow, bindings []portBinding) string {
	name := ""
	for _, addr := range row.Addrs {
		found := ""
		for _, b := range bindings {
			if b.port != row.Port || b.proto != row.Proto || b.addr != addr {
				continue
			}
			if found != "" && found != b.name {
				return ""
			}
			found = b.name
		}
		if found == "" || (name != "" && found != name) {
			return ""
		}
		name = found
	}
	return name
}

func handleServerPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := serverPage.ExecuteTemplate(w, "server", nil); err != nil {
		log.Printf("server: render page: %v", err)
	}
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
	stat.setUsage(pct)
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
			stat.setUsage(float64(v))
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
			stat.setUsage(pct)
			stat.Note = "Intel GPU: share of time outside RC6 sleep, not utilization"
			return stat
		}
	}
	stat.Unavailable = "no GPU with a readable usage counter (amdgpu or Intel i915)"
	return stat
}

// tempSensor is one hwmon reading, matched by driver name and label suffix.
// The labels are tekindar's (Intel MacBook): the i915 GPU has no sensor of its own,
// so GPU is the SMC's graphics core reading inside the CPU package, and RAM is a sensor near the memory.
type tempSensor struct {
	label, driver, suffix, note string
}

var tempSensors = []tempSensor{
	{"CPU temp", "coretemp", "Package id 0", "coretemp: CPU package"},
	{"GPU temp", "macsmc_hwmon", "(TCGC)", "SMC: graphics cores inside the CPU package"},
	{"RAM temp", "macsmc_hwmon", "(TM0P)", "SMC: sensor near the memory, not the chips themselves"},
}

func (s *serverStatus) tempStats() []ServerStat {
	labels, _ := filepath.Glob(filepath.Join(s.sysDir, "class/hwmon/hwmon*/temp*_label"))
	stats := make([]ServerStat, len(tempSensors))
	for i, sensor := range tempSensors {
		stats[i] = ServerStat{Label: sensor.label, Unavailable: "no " + sensor.driver + " sensor labeled " + sensor.suffix}
		for _, labelPath := range labels {
			dir := filepath.Dir(labelPath)
			driver, _ := os.ReadFile(filepath.Join(dir, "name"))
			label, _ := os.ReadFile(labelPath)
			if strings.TrimSpace(string(driver)) != sensor.driver || !strings.HasSuffix(strings.TrimSpace(string(label)), sensor.suffix) {
				continue
			}
			milli, err := readUint(strings.TrimSuffix(labelPath, "_label") + "_input")
			if err != nil {
				stats[i].Unavailable = "can't read " + sensor.driver + " " + sensor.suffix
				break
			}
			stats[i].Unavailable = ""
			stats[i].Value = fmt.Sprintf("%.0f °C", float64(milli)/1000)
			stats[i].Note = sensor.note
			break
		}
	}
	return stats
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
	stat.setUsage(100 * float64(total-available) / float64(total))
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
	full := 100 * float64(used) / float64(usable)
	stat.Value = usedOf(used, fs.Blocks*bsize)
	stat.Note += fmt.Sprintf(", %.0f%% full", full)
	stat.setUsage(full)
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

// listenPorts reads the host's listening sockets, one row per port, protocol and binding.
func (s *serverStatus) listenPorts() ([]PortRow, error) {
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
			return nil, err
		}
		found, err := parseSockets(f, file.proto)
		f.Close()
		if err != nil {
			return nil, err
		}
		sockets = append(sockets, found...)
	}
	return groupPorts(sockets), nil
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

// groupPorts merges sockets on the same port, protocol and binding, sorted by port number.
func groupPorts(sockets []listenSocket) []PortRow {
	type key struct {
		proto string
		port  uint16
		local bool
	}
	addrs := map[key][]netip.Addr{}
	for _, s := range sockets {
		k := key{s.proto, s.port, s.addr.IsLoopback()}
		if !slices.Contains(addrs[k], s.addr) {
			addrs[k] = append(addrs[k], s.addr)
		}
	}
	rows := make([]PortRow, 0, len(addrs))
	for k, a := range addrs {
		rows = append(rows, PortRow{Port: k.port, Proto: k.proto, Local: k.local, Addrs: a})
	}
	networkLast := func(p PortRow) int {
		if p.Local {
			return 0
		}
		return 1
	}
	slices.SortFunc(rows, func(a, b PortRow) int {
		return cmp.Or(
			cmp.Compare(a.Port, b.Port),
			cmp.Compare(a.Proto, b.Proto),
			cmp.Compare(networkLast(a), networkLast(b)),
		)
	})
	return rows
}
