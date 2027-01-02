package processes

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
)

// Sampler records periodic CPU/mem/IO snapshots for the Resource Hogs panel.
type Sampler struct {
	db *sql.DB
}

// NewSampler creates a Sampler backed by the given database.
func NewSampler(db *sql.DB) *Sampler {
	return &Sampler{db: db}
}

// Run starts the sampling loop. Call in a goroutine.
func (s *Sampler) Run() {
	// Short initial delay to let the system settle after startup.
	time.Sleep(20 * time.Second)
	s.sample()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		s.sample()
	}
}

type aggEntry struct {
	username  string
	cpuPct    float64
	memRSSKB  uint64
	ioReadB   int64
	ioWriteB  int64
}

func (s *Sampler) sample() {
	sc := NewScanner()
	procs, err := sc.List()
	if err != nil {
		slog.Debug("process sampler: list failed", "err", err)
		return
	}

	// Aggregate by process name so multi-worker daemons (nginx, postgres, etc.)
	// are counted together.
	agg := make(map[string]*aggEntry, len(procs))
	for _, p := range procs {
		r, w := readIO(p.PID)
		if e, ok := agg[p.Name]; ok {
			e.cpuPct += p.CPUPercent
			e.memRSSKB += p.MemRSS
			e.ioReadB += r
			e.ioWriteB += w
		} else {
			agg[p.Name] = &aggEntry{
				username: p.Username,
				cpuPct:   p.CPUPercent,
				memRSSKB: p.MemRSS,
				ioReadB:  r,
				ioWriteB: w,
			}
		}
	}

	for name, e := range agg {
		if _, err := s.db.Exec(
			`INSERT INTO process_samples (name, username, cpu_pct, mem_rss_kb, io_read_b, io_write_b)
			 VALUES (?,?,?,?,?,?)`,
			name, e.username, e.cpuPct, int64(e.memRSSKB), e.ioReadB, e.ioWriteB,
		); err != nil {
			slog.Debug("process sampler: insert failed", "proc", name, "err", err)
		}
	}

	// Prune samples older than 13 hours (keeps a small buffer past the 12h query window).
	s.db.Exec(`DELETE FROM process_samples WHERE sampled_at < datetime('now', '-13 hours')`)
}

// readIO reads cumulative IO bytes for a PID from /proc/<pid>/io.
// Returns (0,0) if the file is unreadable (e.g. permission denied for some kernel threads).
func readIO(pid int) (readBytes, writeBytes int64) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", pid))
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "read_bytes:") {
			fmt.Sscanf(strings.TrimPrefix(line, "read_bytes:"), " %d", &readBytes)
		} else if strings.HasPrefix(line, "write_bytes:") {
			fmt.Sscanf(strings.TrimPrefix(line, "write_bytes:"), " %d", &writeBytes)
		}
	}
	return
}
