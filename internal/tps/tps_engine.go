package tps

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand"
	"modbus-simulator/internal/model"
	"net"
	"sync"
	"time"
)

type Engine struct {
	mu       sync.Mutex
	host     PrimaryHost
	counters *Counters
	sampler  *Sampler
	cfg      Config
	running  bool
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	rtus     []*virtualRTU
	ports    []uint16
}

func NewEngine(host PrimaryHost, counters *Counters) *Engine {
	return &Engine{
		host:     host,
		counters: counters,
		sampler:  NewSampler(),
		cfg:      DefaultConfig(),
	}
}

func (e *Engine) IsRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

func (e *Engine) StartSampler(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.mu.Lock()
			running := e.running
			endpoints := 1 + len(e.ports)
			bulkTags := 0
			tagsPerRTU := 0
			if running {
				bulkTags = e.cfg.BulkTags
				tagsPerRTU = e.cfg.TagsPerRTU
			}
			extra := len(e.ports)
			e.mu.Unlock()

			totalPoints := e.host.TotalPoints() + bulkTags + extra*tagsPerRTU
			_, advanced := e.sampler.Sample(e.counters, time.Now().UnixMilli(), endpoints, totalPoints)
			if running || advanced || e.counters.ConnectionsOpen.Load() > 0 {
				e.host.Touch()
			}
		}
	}
}

func (e *Engine) Start(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	e.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	bindIP := e.host.BindIP()
	rtus := make([]*virtualRTU, 0, cfg.ExtraRTUs)
	ports := make([]uint16, 0, cfg.ExtraRTUs)

	for i := 0; i < cfg.ExtraRTUs; i++ {
		port := cfg.PortBase + uint16(i)
		addr := fmt.Sprintf("%s:%d", bindIP, port)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			for _, r := range rtus {
				r.close()
			}
			cancel()
			return fmt.Errorf("gagal bind virtual RTU %s: %w", addr, err)
		}
		v := newVirtualRTU(cfg.TagsPerRTU)
		v.ln = ln
		v.port = port
		if ta, ok := ln.Addr().(*net.TCPAddr); ok {
			v.port = uint16(ta.Port)
		}
		rtus = append(rtus, v)
		ports = append(ports, v.port)
	}

	e.host.ConfigureBulk(1, cfg.BulkTable, cfg.AddrBase, cfg.BulkDataType, cfg.BulkTags)

	e.mu.Lock()
	e.cfg = cfg
	e.running = true
	e.cancel = cancel
	e.rtus = rtus
	e.ports = ports
	e.mu.Unlock()

	if cfg.BulkTags > 0 && cfg.ChangeRateHz > 0 {
		period := time.Duration(float64(time.Second) / cfg.ChangeRateHz)
		if period < 2*time.Millisecond {
			period = 2 * time.Millisecond
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			rng := rand.New(rand.NewSource(time.Now().UnixNano()))
			ticker := time.NewTicker(period)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					n := e.host.MutateBulk(rng)
					e.counters.GeneratedValues.Add(n)
				}
			}
		}()
	}

	for _, v := range rtus {
		rtu := v
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			rtu.serve(ctx, e.counters)
		}()

		if cfg.TagsPerRTU > 0 && cfg.ChangeRateHz > 0 {
			period := time.Duration(float64(time.Second) / cfg.ChangeRateHz)
			if period < 5*time.Millisecond {
				period = 5 * time.Millisecond
			}
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(rtu.port)))
				ticker := time.NewTicker(period)
				defer ticker.Stop()
				chaosProb := cfg.ChaosDropPct / 100.0
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if chaosProb > 0 && rng.Float64() < chaosProb {
							rtu.dropAllConns()
							e.counters.ChaosDrops.Add(1)
						}
						n := rtu.mutate(rng)
						e.counters.GeneratedValues.Add(n)
					}
				}
			}()
		}
	}

	if cfg.LoopbackPollers > 0 {
		type pollTarget struct {
			port     uint16
			fc       uint8
			addrBase uint16
			regCount uint16
		}
		var targets []pollTarget
		primaryPort := e.host.PrimaryPort()
		if cfg.BulkTags > 0 && primaryPort > 0 {
			fc := uint8(0x04)
			if cfg.BulkTable == model.TableHoldingRegister {
				fc = 0x03
			}
			regs := uint16(cfg.BulkTags) * model.RegisterCount(cfg.BulkDataType)
			targets = append(targets, pollTarget{
				port:     primaryPort,
				fc:       fc,
				addrBase: cfg.AddrBase,
				regCount: regs,
			})
		}
		for _, p := range ports {
			targets = append(targets, pollTarget{
				port:     p,
				fc:       0x04,
				addrBase: 0,
				regCount: uint16(cfg.TagsPerRTU) * 2,
			})
		}
		if len(targets) == 0 && primaryPort > 0 {
			targets = append(targets, pollTarget{
				port:     primaryPort,
				fc:       0x04,
				addrBase: 0,
				regCount: 10,
			})
		}
		pollInterval := time.Duration(float64(time.Second) / math.Max(1, cfg.ChangeRateHz))
		if pollInterval < 20*time.Millisecond {
			pollInterval = 20 * time.Millisecond
		}
		for i := 0; i < cfg.LoopbackPollers && len(targets) > 0; i++ {
			tgt := targets[i%len(targets)]
			e.wg.Add(1)
			go func(idx int, pt pollTarget) {
				defer e.wg.Done()
				runLoopbackPoller(ctx, pt.port, pt.fc, pt.addrBase, pt.regCount, pollInterval)
			}(i, tgt)
		}
	}

	e.host.Log(true, "tps", fmt.Sprintf("Generator TPS aktif: %d bulk tag + %d virtual RTU @ %.1f Hz", cfg.BulkTags, cfg.ExtraRTUs, cfg.ChangeRateHz))
	e.host.Touch()
	return nil
}

func runLoopbackPoller(ctx context.Context, port uint16, fc uint8, addrBase, totalRegs uint16, interval time.Duration) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	var conn net.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	var txID uint16
	hdr := make([]byte, 7)
	req := make([]byte, 12)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if conn == nil {
				c, err := net.DialTimeout("tcp", addr, time.Second)
				if err != nil {
					continue
				}
				conn = c
			}
			var off uint16
			for off < totalRegs {
				qty := totalRegs - off
				if qty > 50 {
					qty = 50
				}
				txID++
				binary.BigEndian.PutUint16(req[0:2], txID)
				binary.BigEndian.PutUint16(req[2:4], 0)
				binary.BigEndian.PutUint16(req[4:6], 6)
				req[6] = 1
				req[7] = fc
				binary.BigEndian.PutUint16(req[8:10], addrBase+off)
				binary.BigEndian.PutUint16(req[10:12], qty)

				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				if _, err := conn.Write(req); err != nil {
					_ = conn.Close()
					conn = nil
					break
				}
				if _, err := io.ReadFull(conn, hdr); err != nil {
					_ = conn.Close()
					conn = nil
					break
				}
				plen := int(binary.BigEndian.Uint16(hdr[4:6])) - 1
				if plen < 1 || plen > 256 {
					_ = conn.Close()
					conn = nil
					break
				}
				buf := make([]byte, plen)
				if _, err := io.ReadFull(conn, buf); err != nil {
					_ = conn.Close()
					conn = nil
					break
				}
				off += qty
			}
		}
	}
}

func (e *Engine) Stop() {
	e.mu.Lock()
	cancel := e.cancel
	rtus := e.rtus
	wasRunning := e.running
	e.running = false
	e.cancel = nil
	e.rtus = nil
	e.ports = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, r := range rtus {
		r.close()
	}
	e.wg.Wait()
	e.host.ConfigureBulk(1, e.cfg.BulkTable, e.cfg.AddrBase, e.cfg.BulkDataType, 0)
	if wasRunning {
		e.host.Log(true, "tps", "Generator TPS dihentikan")
		e.host.Touch()
	}
}

func (e *Engine) Burst(count int) (int, error) {
	if count < 1 {
		count = 1
	}
	if count > 200000 {
		count = 200000
	}
	e.mu.Lock()
	rtus := append([]*virtualRTU(nil), e.rtus...)
	bulkTags := e.cfg.BulkTags
	e.mu.Unlock()

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	if bulkTags > 0 {
		n, err := e.host.BurstBulk(count, rng)
		if err != nil {
			return 0, err
		}
		e.counters.GeneratedValues.Add(uint64(n))
		e.host.Log(true, "tps", fmt.Sprintf("Burst terkirim: %d mutasi nilai", n))
		e.host.Touch()
		return n, nil
	}
	if len(rtus) > 0 {
		for _, r := range rtus {
			r.mutate(rng)
		}
		e.counters.GeneratedValues.Add(uint64(count))
		e.host.Log(true, "tps", fmt.Sprintf("Burst virtual RTU: %d mutasi nilai", count))
		e.host.Touch()
		return count, nil
	}
	return 0, fmt.Errorf("aktifkan Generator TPS terlebih dahulu sebelum mengirim burst")
}

func (e *Engine) Snapshot() Status {
	latest, hist := e.sampler.Snapshot()
	e.mu.Lock()
	defer e.mu.Unlock()
	ports := make([]uint16, len(e.ports))
	copy(ports, e.ports)
	bulkActive := 0
	if e.running {
		bulkActive = e.cfg.BulkTags
	}
	return Status{
		Running:        e.running,
		Config:         e.cfg,
		BulkActive:     bulkActive,
		ActiveRTUPorts: ports,
		Metrics:        latest,
		History:        hist,
	}
}
