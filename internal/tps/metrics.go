package tps

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const historyLen = 60

type Counters struct {
	ConnectionsOpen    atomic.Int64
	GeneratedValues    atomic.Uint64
	DeliveredValues    atomic.Uint64
	PollRequests       atomic.Uint64
	WriteRequests      atomic.Uint64
	ExceptionResponses atomic.Uint64
	ChaosDrops         atomic.Uint64
}

type Sample struct {
	TsMs             int64   `json:"ts_ms"`
	GeneratedPerS    float64 `json:"generated_per_s"`
	DeliveredPerS    float64 `json:"delivered_per_s"`
	RequestsPerS     float64 `json:"requests_per_s"`
	WritesPerS       float64 `json:"writes_per_s"`
	ConnectionsOpen  int64   `json:"connections_open"`
	ActiveEndpoints  int     `json:"active_endpoints"`
	RegisteredPoints int     `json:"registered_points"`
	ChaosDrops       uint64  `json:"chaos_drops"`
	CPUPct           float64 `json:"cpu_pct"`
	RSSMB            float64 `json:"rss_mb"`
}

type Sampler struct {
	mu          sync.Mutex
	prevGen     uint64
	prevDeliv   uint64
	prevReqs    uint64
	prevWrites  uint64
	prevAt      time.Time
	prevTicks   uint64
	hasPrevTick bool
	latest      Sample
	history     []Sample
}

func NewSampler() *Sampler {
	ticks, ok := readProcTicks()
	return &Sampler{
		prevAt:      time.Now(),
		prevTicks:   ticks,
		hasPrevTick: ok,
		history:     make([]Sample, 0, historyLen),
	}
}

func (s *Sampler) Sample(c *Counters, tsMs int64, endpoints, points int) (Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	dt := now.Sub(s.prevAt).Seconds()
	if dt < 0.05 {
		dt = 0.05
	}
	s.prevAt = now

	gen := c.GeneratedValues.Load()
	deliv := c.DeliveredValues.Load()
	reqs := c.PollRequests.Load()
	writes := c.WriteRequests.Load()

	ticks, ok := readProcTicks()
	cpuPct := 0.0
	if s.hasPrevTick && ok && ticks >= s.prevTicks {
		cpuPct = (float64(ticks-s.prevTicks) / 100.0 / dt) * 100.0
	}
	s.prevTicks = ticks
	s.hasPrevTick = ok

	sample := Sample{
		TsMs:             tsMs,
		GeneratedPerS:    float64(satSub(gen, s.prevGen)) / dt,
		DeliveredPerS:    float64(satSub(deliv, s.prevDeliv)) / dt,
		RequestsPerS:     float64(satSub(reqs, s.prevReqs)) / dt,
		WritesPerS:       float64(satSub(writes, s.prevWrites)) / dt,
		ConnectionsOpen:  c.ConnectionsOpen.Load(),
		ActiveEndpoints:  endpoints,
		RegisteredPoints: points,
		ChaosDrops:       c.ChaosDrops.Load(),
		CPUPct:           float64(int(cpuPct*10+0.5)) / 10.0,
		RSSMB:            readRSSMB(),
	}

	advanced := reqs != s.prevReqs || gen != s.prevGen || deliv != s.prevDeliv
	s.prevGen = gen
	s.prevDeliv = deliv
	s.prevReqs = reqs
	s.prevWrites = writes

	s.latest = sample
	if len(s.history) >= historyLen {
		copy(s.history, s.history[1:])
		s.history[len(s.history)-1] = sample
	} else {
		s.history = append(s.history, sample)
	}
	return sample, advanced
}

func (s *Sampler) Snapshot() (Sample, []Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hist := make([]Sample, len(s.history))
	copy(hist, s.history)
	return s.latest, hist
}

func satSub(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return 0
}

func readProcTicks() (uint64, bool) {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, false
	}
	text := string(b)
	idx := strings.LastIndexByte(text, ')')
	if idx < 0 || idx+2 >= len(text) {
		return 0, false
	}
	fields := strings.Fields(text[idx+2:])
	if len(fields) <= 12 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return utime + stime, true
}

func readRSSMB() float64 {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0
	}
	mb := pages * 4096.0 / (1024.0 * 1024.0)
	return float64(int(mb*10+0.5)) / 10.0
}
