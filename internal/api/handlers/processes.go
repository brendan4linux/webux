package handlers

import (
	"database/sql"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/brendan4linux/webux/internal/learn"
	"github.com/brendan4linux/webux/internal/system/processes"
)

// ProcessesHandler serves live process data from /proc.
type ProcessesHandler struct {
	learn *learn.Store
	db    *sql.DB
}

func NewProcessesHandler(ls *learn.Store, db *sql.DB) *ProcessesHandler {
	return &ProcessesHandler{learn: ls, db: db}
}

// List handles GET /api/processes?sort=cpu&order=desc&filter=nginx
func (h *ProcessesHandler) List(w http.ResponseWriter, r *http.Request) {
	sortField := r.URL.Query().Get("sort")
	if sortField == "" {
		sortField = "cpu"
	}
	order := r.URL.Query().Get("order")
	asc := order == "asc"

	ctx := learn.WithContext(r.Context(), "processes")

	scanner := processes.NewScanner()
	procs, err := scanner.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	processes.SortBy(procs, sortField, asc)

	h.learn.Echo(ctx, processes.CLIEquivalent(),
		"Lists all running processes with CPU and memory usage from /proc")

	writeJSON(w, map[string]interface{}{
		"processes": procs,
		"count":     len(procs),
	})
}

// Hog is a top resource consumer over the past 12 hours.
type Hog struct {
	Name        string  `json:"name"`
	Username    string  `json:"username"`
	SampleCount int     `json:"sample_count"`
	AvgCPU      float64 `json:"avg_cpu"`
	MaxCPU      float64 `json:"max_cpu"`
	AvgMemKB    int64   `json:"avg_mem_kb"`
	IORead12hB  int64   `json:"io_read_12h_b"`
	IOWrite12hB int64   `json:"io_write_12h_b"`
	IsHog       bool    `json:"is_hog"` // avg CPU > 75%
}

// Hogs handles GET /api/processes/hogs
func (h *ProcessesHandler) Hogs(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		writeJSON(w, map[string]interface{}{"hogs": []Hog{}})
		return
	}

	rows, err := h.db.Query(`
		SELECT
			name, username,
			COUNT(*)                    AS sample_count,
			ROUND(AVG(cpu_pct), 1)      AS avg_cpu,
			ROUND(MAX(cpu_pct), 1)      AS max_cpu,
			ROUND(AVG(mem_rss_kb))      AS avg_mem_kb,
			MAX(io_read_b) - MIN(io_read_b)   AS io_read_12h_b,
			MAX(io_write_b) - MIN(io_write_b) AS io_write_12h_b
		FROM process_samples
		WHERE sampled_at > datetime('now', '-12 hours')
		GROUP BY name
		HAVING sample_count >= 2
		ORDER BY avg_cpu DESC
		LIMIT 10
	`)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var hogs []Hog
	for rows.Next() {
		var hog Hog
		if err := rows.Scan(&hog.Name, &hog.Username, &hog.SampleCount,
			&hog.AvgCPU, &hog.MaxCPU, &hog.AvgMemKB,
			&hog.IORead12hB, &hog.IOWrite12hB); err != nil {
			continue
		}
		hog.IsHog = hog.AvgCPU > 75
		hogs = append(hogs, hog)
	}
	if hogs == nil {
		hogs = []Hog{}
	}
	writeJSON(w, map[string]interface{}{"hogs": hogs})
}

// Kill handles POST /api/processes/{pid}/kill
func (h *ProcessesHandler) Kill(w http.ResponseWriter, r *http.Request) {
	// chi URL param requires the router to be set up with {pid}
	// We read it from the URL path manually for now
	pid := chi.URLParam(r, "pid")

	ctx := learn.WithContext(r.Context(), "processes")
	h.learn.Echo(ctx,
		"kill -TERM "+pid,
		"Sends SIGTERM to process "+pid+", asking it to terminate gracefully")

	// TODO: implement actual kill — requires careful permission checking
	writeJSON(w, map[string]interface{}{
		"ok":  false,
		"msg": "kill not yet implemented — coming next sprint",
	})
}
