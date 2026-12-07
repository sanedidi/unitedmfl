package api

import (
	"bufio"
	"context"
	"crypto/tls"
	"database/sql"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// Dashboard «Server holati»: CPU, memory and disk of the host, what takes the
// disk, the containers, the last deploy and backup, the SSL certificate.
// /proc/stat, /proc/meminfo, /proc/loadavg and /proc/uptime are not namespaced,
// so inside the api container they describe the whole server; the uploads
// volume lives on the server's disk, so its statfs is the server's disk.

// BotHealth is a Telegram bot running in this process (tgbot.Bot).
type BotHealth interface {
	Health() (username string, lastOK time.Time, lastErr string)
}

type sysState struct {
	mu sync.Mutex

	cpuPct             float64
	cpuOK              bool
	prevIdle, prevTotl uint64

	sizes   map[string]int64 // uploads, backups: walking 100 GB of files is slow, so every 15 min
	sizesAt time.Time

	ssl   *sslInfo
	sslAt time.Time

	bots map[string]BotHealth
}

type sslInfo struct {
	Host      string     `json:"host"`
	ExpiresAt *time.Time `json:"expires_at"`
	DaysLeft  *int       `json:"days_left"`
	Error     string     `json:"error,omitempty"`
}

var processStarted = time.Now()

// SetBot registers a running Telegram bot for the dashboard ("live", "media").
func (s *Server) SetBot(key string, b BotHealth) {
	s.sys.mu.Lock()
	defer s.sys.mu.Unlock()
	if s.sys.bots == nil {
		s.sys.bots = map[string]BotHealth{}
	}
	s.sys.bots[key] = b
}

// RunSystemSampler keeps the CPU load, folder sizes, the daily disk sample and
// the SSL expiry fresh for the dashboard.
func (s *Server) RunSystemSampler(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	s.sampleCPU()
	s.sampleSlow(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.sampleCPU()
			s.sys.mu.Lock()
			slow := time.Since(s.sys.sizesAt) > 15*time.Minute
			s.sys.mu.Unlock()
			if slow {
				s.sampleSlow(ctx)
			}
		}
	}
}

func (s *Server) sampleCPU() {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return
	}
	fields := strings.Fields(sc.Text()) // cpu user nice system idle iowait irq softirq steal ...
	if len(fields) < 5 || fields[0] != "cpu" {
		return
	}
	var total, idle uint64
	for i, v := range fields[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		if i >= 8 { // guest time is already counted in user
			break
		}
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	s.sys.mu.Lock()
	defer s.sys.mu.Unlock()
	if s.sys.prevTotl > 0 && total > s.sys.prevTotl {
		dt, di := float64(total-s.sys.prevTotl), float64(idle-s.sys.prevIdle)
		s.sys.cpuPct = max(0, min(100, (dt-di)/dt*100))
		s.sys.cpuOK = true
	}
	s.sys.prevTotl, s.sys.prevIdle = total, idle
}

func (s *Server) sampleSlow(ctx context.Context) {
	sizes := map[string]int64{"uploads": dirSize(s.Cfg.UploadDir)}
	if s.Cfg.BackupDir != "" {
		sizes["backups"] = dirSize(s.Cfg.BackupDir)
	}
	ssl := s.checkSSL()
	s.sys.mu.Lock()
	s.sys.sizes, s.sys.sizesAt = sizes, time.Now()
	refreshSSL := s.sys.ssl == nil || time.Since(s.sys.sslAt) > 6*time.Hour || s.sys.ssl.Error != ""
	if refreshSSL {
		s.sys.ssl, s.sys.sslAt = ssl, time.Now()
	}
	s.sys.mu.Unlock()
	if total, used, ok := diskUsage(s.Cfg.UploadDir); ok && s.DB != nil {
		day := time.Now().In(tashkent).Format("2006-01-02")
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO server_disk_daily (day, used_bytes, total_bytes) VALUES ($1, $2, $3)
			ON CONFLICT (day) DO UPDATE SET used_bytes = EXCLUDED.used_bytes, total_bytes = EXCLUDED.total_bytes, updated_at = now()`, day, used, total); err != nil {
			slog.Warn("disk sample", "err", err)
		}
	}
}

func dirSize(root string) int64 {
	var n int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable folder: count what we can
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

func diskUsage(path string) (total, used int64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bs := uint64(st.Bsize)
	t := st.Blocks * bs
	u := t - min(t, st.Bfree*bs) // really written (the free figure below leaves out root's reserve)
	return int64(t), int64(u), t > 0
}

func diskFree(path string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return int64(st.Bavail * uint64(st.Bsize))
}

// checkSSL reads the certificate the site really serves.
func (s *Server) checkSSL() *sslInfo {
	u, err := url.Parse(s.Cfg.SiteURL)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" {
		return nil
	}
	host := u.Hostname()
	info := &sslInfo{Host: host}
	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(d, "tcp", net.JoinHostPort(host, "443"), &tls.Config{ServerName: host})
	if err != nil {
		info.Error = err.Error()
		// an invalid or expired certificate: still read its date
		c2, err2 := tls.DialWithDialer(d, "tcp", net.JoinHostPort(host, "443"), &tls.Config{ServerName: host, InsecureSkipVerify: true}) //nolint:gosec // only reads the expiry date
		if err2 != nil {
			return info
		}
		conn = c2
	}
	defer conn.Close()
	if certs := conn.ConnectionState().PeerCertificates; len(certs) > 0 {
		exp := certs[0].NotAfter
		days := int(time.Until(exp).Hours() / 24)
		info.ExpiresAt, info.DaysLeft = &exp, &days
	}
	return info
}

func readMeminfo() (total, avail int64, ok bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), ":")
		n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		switch k {
		case "MemTotal":
			total = n * 1024
		case "MemAvailable":
			avail = n * 1024
		}
	}
	return total, avail, total > 0
}

func readFirstLine(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

type svcCheck struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	OK        bool   `json:"ok"`
	LatencyMS *int64 `json:"latency_ms"`
	Note      string `json:"note,omitempty"`
}

func (s *Server) checkServices(ctx context.Context) []svcCheck {
	type job struct {
		key, label string
		run        func(context.Context) error
	}
	httpProbe := func(u string) func(context.Context) error {
		return func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return err
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			res.Body.Close()
			if res.StatusCode >= 500 {
				return httpx.BadRequest(res.Status)
			}
			return nil
		}
	}
	jobs := []job{{"db", "PostgreSQL", func(ctx context.Context) error { return s.DB.PingContext(ctx) }}}
	if s.Cfg.WebInternalURL != "" {
		jobs = append(jobs, job{"web", "Sayt (Next.js)", httpProbe(s.Cfg.WebInternalURL + "/robots.txt")})
	}
	if s.Cfg.AIServiceURL != "" {
		jobs = append(jobs, job{"ai", "AI-servis", httpProbe(s.Cfg.AIServiceURL + "/healthz")})
	}
	if s.Cfg.ProxyInternalURL != "" {
		jobs = append(jobs, job{"proxy", "Proxy (Caddy)", httpProbe(s.Cfg.ProxyInternalURL + "/robots.txt")})
	}
	out := make([]svcCheck, len(jobs)+1)
	zero := int64(0)
	out[0] = svcCheck{Key: "api", Label: "API (Go)", OK: true, LatencyMS: &zero, Note: processStarted.UTC().Format(time.RFC3339)}
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			t0 := time.Now()
			err := j.run(c)
			ms := time.Since(t0).Milliseconds()
			r := svcCheck{Key: j.key, Label: j.label, OK: err == nil, LatencyMS: &ms}
			if err != nil {
				r.LatencyMS, r.Note = nil, err.Error()
			}
			out[i+1] = r
		}()
	}
	wg.Wait()
	return out
}

type backupInfo struct {
	LastAt   *time.Time `json:"last_at"`
	LastSize int64      `json:"last_size"`
	Files    int        `json:"files"`
}

func lastBackup(dir string) *backupInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	b := &backupInfo{}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		b.Files++
		// a backup run writes db-*.dump and uploads-*.tar.gz: the newest db dump marks the run
		if strings.HasPrefix(e.Name(), "db-") {
			if t := fi.ModTime(); b.LastAt == nil || t.After(*b.LastAt) {
				b.LastAt, b.LastSize = &t, fi.Size()
			}
		}
	}
	return b
}

// systemStatus answers GET /admin/dashboard/system.
func (s *Server) systemStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := map[string]any{"checked_at": time.Now()}

	host := map[string]any{"cpus": runtime.NumCPU(), "kernel": readFirstLine("/proc/sys/kernel/osrelease")}
	if f := strings.Fields(readFirstLine("/proc/loadavg")); len(f) >= 3 {
		host["load"] = f[:3]
	}
	if f := strings.Fields(readFirstLine("/proc/uptime")); len(f) >= 1 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			host["uptime_sec"] = int64(v)
		}
	}
	out["host"] = host

	s.sys.mu.Lock()
	if s.sys.cpuOK {
		out["cpu"] = map[string]any{"percent": s.sys.cpuPct}
	}
	sizes, sizesAt, ssl := s.sys.sizes, s.sys.sizesAt, s.sys.ssl
	s.sys.mu.Unlock()
	if t, a, ok := readMeminfo(); ok {
		out["mem"] = map[string]any{"total": t, "used": t - a}
	}

	if total, used, ok := diskUsage(s.Cfg.UploadDir); ok {
		free := diskFree(s.Cfg.UploadDir)
		disk := map[string]any{"total": total, "used": used, "free": free}
		if used+free > 0 { // as df: root's reserve is neither used nor free for us
			disk["percent"] = float64(used) / float64(used+free) * 100
		}
		parts := map[string]int64{}
		var dbSize int64
		if err := s.DB.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&dbSize); err == nil {
			parts["db"] = dbSize
		}
		known := dbSize
		for k, v := range sizes {
			parts[k] = v
			known += v
		}
		parts["other"] = max(0, used-known) // the system, Docker images and container logs
		disk["parts"] = parts
		if !sizesAt.IsZero() {
			disk["sizes_at"] = sizesAt
		}
		// growth: from the oldest sample of the last 4 weeks (at least 3 days back)
		var oldDay time.Time
		var oldUsed int64
		err := s.DB.QueryRowContext(ctx, `SELECT day, used_bytes FROM server_disk_daily
			WHERE day >= current_date - 28 AND day <= current_date - 3 ORDER BY day LIMIT 1`).Scan(&oldDay, &oldUsed)
		if err == nil {
			days := time.Since(oldDay).Hours() / 24
			perWeek := float64(used-oldUsed) / days * 7
			disk["growth_per_week"] = int64(perWeek)
			if perWeek > 0 {
				disk["weeks_left"] = float64(disk["free"].(int64)) / perWeek
			}
		} else if err != sql.ErrNoRows {
			slog.Warn("disk growth", "err", err)
		}
		out["disk"] = disk
	}

	out["services"] = s.checkServices(ctx)
	ver := map[string]any{"started_at": processStarted}
	if c := os.Getenv("APP_COMMIT"); c != "" {
		ver["commit"] = c
	}
	if b := os.Getenv("APP_BUILT_AT"); b != "" {
		ver["built_at"] = b
	}
	out["version"] = ver
	if s.Cfg.BackupDir != "" {
		out["backup"] = lastBackup(s.Cfg.BackupDir) // null: the folder is not mounted
	}
	if ssl != nil {
		out["ssl"] = ssl
	}
	httpx.JSON(w, http.StatusOK, out)
}
